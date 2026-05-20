package scheduler

import (
	"bytes"
	"context"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeLanguage(t *testing.T) {
	tests := map[string]string{
		"c++":     "c++",
		"CPP":     "cpp",
		" cxx ":   "cpp",
		"python3": "python",
		"py":      "py",
		"rs":      "rs",
	}

	for input, want := range tests {
		if got := normalizeLanguage(input); got != want {
			t.Fatalf("normalizeLanguage(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestLookupLanguage(t *testing.T) {
	languages := defaultLanguageSpecs()

	spec, ok := lookupLanguage(languages, "CPP")
	if !ok {
		t.Fatal("expected cpp language to resolve")
	}
	if spec.Image != "oj-judger:cpp" {
		t.Fatalf("unexpected image %q", spec.Image)
	}
	if !spec.NeedsCompile {
		t.Fatal("expected cpp to need compile")
	}
}

func TestLookupRustLanguage(t *testing.T) {
	languages := defaultLanguageSpecs()

	spec, ok := lookupLanguage(languages, "rs")
	if !ok {
		t.Fatal("expected rust language to resolve")
	}
	if spec.Image != "oj-judger:rust" {
		t.Fatalf("unexpected image %q", spec.Image)
	}
	if !spec.NeedsCompile {
		t.Fatal("expected rust to need compile")
	}
}

func TestBuildCompileRequest(t *testing.T) {
	cfg := LoadConfigFromEnv()
	spec, _ := lookupLanguage(cfg.Languages, "c++")
	request := judgeRequest{
		Source:           []byte("int main() { return 0; }"),
		TimeLimit:        2 * time.Second,
		MemoryLimitBytes: 128 << 20,
	}

	payload := buildCompileRequest(cfg, spec, request)
	if len(payload.Cmd) != 1 {
		t.Fatalf("expected one compile command, got %d", len(payload.Cmd))
	}
	cmd := payload.Cmd[0]
	if cmd.CopyIn[spec.SourceName] == nil {
		t.Fatalf("expected source %q in copyIn", spec.SourceName)
	}
	if len(cmd.CopyOutCached) != 1 || cmd.CopyOutCached[0] != spec.BinaryName {
		t.Fatalf("unexpected cached outputs: %#v", cmd.CopyOutCached)
	}
	if cmd.MemoryLimit < 512<<20 {
		t.Fatalf("expected compile memory floor, got %d", cmd.MemoryLimit)
	}
	if cmd.CopyOutMax != cfg.MaxBinaryBytes {
		t.Fatalf("expected compile binary limit %d, got %d", cfg.MaxBinaryBytes, cmd.CopyOutMax)
	}
}

func TestBuildRunRequestForCompiledLanguage(t *testing.T) {
	cfg := LoadConfigFromEnv()
	spec, _ := lookupLanguage(cfg.Languages, "cpp")
	request := judgeRequest{
		Source:           []byte("int main() { return 0; }"),
		Stdin:            "42\n",
		TimeLimit:        1500 * time.Millisecond,
		MemoryLimitBytes: 64 << 20,
	}

	payload := buildRunRequest(cfg, spec, request, "binary-id")
	cmd := payload.Cmd[0]
	copyIn, ok := cmd.CopyIn[spec.BinaryName].(map[string]string)
	if !ok {
		t.Fatalf("expected binary copyIn map, got %#v", cmd.CopyIn[spec.BinaryName])
	}
	if copyIn["fileId"] != "binary-id" {
		t.Fatalf("unexpected binary fileId %q", copyIn["fileId"])
	}
	if cmd.CPULimit != int64(request.TimeLimit) {
		t.Fatalf("unexpected cpu limit %d", cmd.CPULimit)
	}
}

func TestBuildRunRequestForInterpretedLanguage(t *testing.T) {
	cfg := LoadConfigFromEnv()
	spec, _ := lookupLanguage(cfg.Languages, "python")
	request := judgeRequest{
		Source:           []byte("print(input())\n"),
		Stdin:            "hello\n",
		TimeLimit:        1500 * time.Millisecond,
		MemoryLimitBytes: 64 << 20,
	}

	payload := buildRunRequest(cfg, spec, request, "")
	cmd := payload.Cmd[0]
	copyIn, ok := cmd.CopyIn[spec.SourceName].(map[string]string)
	if !ok {
		t.Fatalf("expected source copyIn map, got %#v", cmd.CopyIn[spec.SourceName])
	}
	if copyIn["content"] != string(request.Source) {
		t.Fatalf("unexpected source content %q", copyIn["content"])
	}
	if got, want := cmd.Args[0], "python3"; got != want {
		t.Fatalf("unexpected run command %q, want %q", got, want)
	}
}

func TestWorkerPoolLimitsConcurrency(t *testing.T) {
	cfg := LoadConfigFromEnv()
	cfg.MaxWorkers = 1
	cfg.MaxQueueSize = 8
	cfg.RequestTimeout = time.Second

	var active int32
	var maxActive int32
	block := make(chan struct{})

	s := newServer(cfg, func(ctx context.Context, spec LanguageSpec, req judgeRequest) (judgeResponse, error) {
		current := atomic.AddInt32(&active, 1)
		defer atomic.AddInt32(&active, -1)
		for {
			observed := atomic.LoadInt32(&maxActive)
			if current <= observed || atomic.CompareAndSwapInt32(&maxActive, observed, current) {
				break
			}
		}
		<-block
		return judgeResponse{Language: spec.Name}, nil
	})

	handler := http.NewServeMux()
	handler.HandleFunc("/judge", s.handleJudge)

	var wg sync.WaitGroup
	responses := make([]*httptest.ResponseRecorder, 3)
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			req := newJudgeRequest(t, "python", "main.py", []byte("print('x')\n"), "")
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			responses[idx] = rr
		}(i)
	}

	time.Sleep(100 * time.Millisecond)
	close(block)
	wg.Wait()

	if got := atomic.LoadInt32(&maxActive); got != 1 {
		t.Fatalf("expected max active workers 1, got %d", got)
	}
	for i, rr := range responses {
		if rr.Code != http.StatusOK {
			t.Fatalf("response %d returned status %d, body=%s", i, rr.Code, rr.Body.String())
		}
	}
}

func TestQueueSaturationReturnsServiceUnavailable(t *testing.T) {
	cfg := LoadConfigFromEnv()
	cfg.MaxWorkers = 1
	cfg.MaxQueueSize = 0
	cfg.RequestTimeout = 50 * time.Millisecond

	block := make(chan struct{})
	s := newServer(cfg, func(ctx context.Context, spec LanguageSpec, req judgeRequest) (judgeResponse, error) {
		<-block
		return judgeResponse{Language: spec.Name}, nil
	})

	go func() {
		req := newJudgeRequest(t, "python", "main.py", []byte("print('x')\n"), "")
		rr := httptest.NewRecorder()
		s.handleJudge(rr, req)
	}()

	time.Sleep(20 * time.Millisecond)

	req := newJudgeRequest(t, "python", "main.py", []byte("print('x')\n"), "")
	rr := httptest.NewRecorder()
	s.handleJudge(rr, req)
	close(block)

	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status %d, got %d, body=%s", http.StatusServiceUnavailable, rr.Code, rr.Body.String())
	}
}

func newJudgeRequest(t *testing.T, language string, filename string, source []byte, stdin string) *http.Request {
	t.Helper()

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("language", language)
	if stdin != "" {
		_ = writer.WriteField("stdin", stdin)
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := io.Copy(part, bytes.NewReader(source)); err != nil {
		t.Fatalf("copy source: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close writer: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "/judge", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}
