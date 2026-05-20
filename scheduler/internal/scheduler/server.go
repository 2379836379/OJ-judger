package scheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type judgeRequest struct {
	Language         string
	SourceName       string
	Source           []byte
	Stdin            string
	TimeLimit        time.Duration
	MemoryLimitBytes int64
}

type judgeResponse struct {
	Language   string       `json:"language"`
	Image      string       `json:"image"`
	SourceName string       `json:"source_name"`
	Compile    *phaseResult `json:"compile,omitempty"`
	Run        *phaseResult `json:"run,omitempty"`
}

type phaseResult struct {
	Status      string            `json:"status"`
	ExitStatus  int               `json:"exit_status"`
	TimeNS      int64             `json:"time_ns"`
	RunTimeNS   int64             `json:"run_time_ns"`
	MemoryBytes int64             `json:"memory_bytes"`
	Stdout      string            `json:"stdout,omitempty"`
	Stderr      string            `json:"stderr,omitempty"`
	Error       string            `json:"error,omitempty"`
	FileIDs     map[string]string `json:"file_ids,omitempty"`
}

type errorResponse struct {
	Error string `json:"error"`
}

type server struct {
	cfg        Config
	httpClient *http.Client
	jobs       chan judgeJob
	jobSlots   chan struct{}
	executor   judgeExecutor
}

type judgeJob struct {
	ctx      context.Context
	spec     LanguageSpec
	request  judgeRequest
	response chan judgeJobResult
}

type judgeJobResult struct {
	response judgeResponse
	err      error
}

type judgeExecutor func(context.Context, LanguageSpec, judgeRequest) (judgeResponse, error)

type statusError struct {
	status int
	msg    string
}

func (e statusError) Error() string {
	return e.msg
}

func NewServer(cfg Config) http.Handler {
	s := newServer(cfg, nil)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/judge", s.handleJudge)
	return mux
}

func newServer(cfg Config, executor judgeExecutor) *server {
	s := &server{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: cfg.RequestTimeout,
		},
		jobs:     make(chan judgeJob, cfg.MaxQueueSize),
		jobSlots: make(chan struct{}, cfg.MaxWorkers+cfg.MaxQueueSize),
	}
	if executor != nil {
		s.executor = executor
	} else {
		s.executor = s.executeJudge
	}
	for i := 0; i < cfg.MaxWorkers; i++ {
		go s.worker()
	}
	return s
}

func (s *server) worker() {
	for job := range s.jobs {
		if err := job.ctx.Err(); err != nil {
			s.releaseJobSlot()
			job.response <- judgeJobResult{err: err}
			continue
		}

		response, err := s.executor(job.ctx, job.spec, job.request)
		s.releaseJobSlot()
		job.response <- judgeJobResult{response: response, err: err}
	}
}

func (s *server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status":          "ok",
		"max_workers":     s.cfg.MaxWorkers,
		"max_queue_size":  s.cfg.MaxQueueSize,
		"queued_requests": len(s.jobs),
	})
}

func (s *server) handleJudge(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.RequestTimeout)
	defer cancel()

	request, err := s.parseJudgeRequest(r)
	if err != nil {
		writeStatusError(w, err)
		return
	}

	spec, ok := lookupLanguage(s.cfg.Languages, request.Language)
	if !ok {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: fmt.Sprintf("unsupported language %q", request.Language)})
		return
	}

	job := judgeJob{
		ctx:      ctx,
		spec:     spec,
		request:  request,
		response: make(chan judgeJobResult, 1),
	}
	if err := s.enqueueJob(ctx, job); err != nil {
		writeStatusError(w, err)
		return
	}

	select {
	case result := <-job.response:
		if result.err != nil {
			if errors.Is(result.err, context.DeadlineExceeded) || errors.Is(result.err, context.Canceled) {
				writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "judge request timed out while waiting for execution"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, errorResponse{Error: result.err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, result.response)
	case <-ctx.Done():
		writeJSON(w, http.StatusServiceUnavailable, errorResponse{Error: "judge request timed out while waiting for execution"})
	}
}

func (s *server) enqueueJob(ctx context.Context, job judgeJob) error {
	select {
	case s.jobSlots <- struct{}{}:
	case <-ctx.Done():
		return statusError{status: http.StatusServiceUnavailable, msg: "judge queue is full or unavailable"}
	}

	select {
	case s.jobs <- job:
		return nil
	case <-ctx.Done():
		s.releaseJobSlot()
		return statusError{status: http.StatusServiceUnavailable, msg: "judge queue is full or unavailable"}
	}
}

func (s *server) releaseJobSlot() {
	select {
	case <-s.jobSlots:
	default:
	}
}

func (s *server) parseJudgeRequest(r *http.Request) (judgeRequest, error) {
	if err := r.ParseMultipartForm(s.cfg.MaxUploadBytes); err != nil {
		return judgeRequest{}, statusError{status: http.StatusBadRequest, msg: fmt.Sprintf("invalid multipart form: %v", err)}
	}

	language := strings.TrimSpace(r.FormValue("language"))
	if language == "" {
		return judgeRequest{}, statusError{status: http.StatusBadRequest, msg: "language is required"}
	}

	file, header, err := findSourceFile(r)
	if err != nil {
		return judgeRequest{}, statusError{status: http.StatusBadRequest, msg: err.Error()}
	}
	defer file.Close()

	source, err := io.ReadAll(io.LimitReader(file, s.cfg.MaxUploadBytes+1))
	if err != nil {
		return judgeRequest{}, statusError{status: http.StatusBadRequest, msg: fmt.Sprintf("read source file: %v", err)}
	}
	if int64(len(source)) > s.cfg.MaxUploadBytes {
		return judgeRequest{}, statusError{status: http.StatusBadRequest, msg: "source file exceeds size limit"}
	}

	timeLimit, err := parsePositiveInt(r.FormValue("time_limit_ms"), int(s.cfg.DefaultTimeLimit/time.Millisecond), "time_limit_ms")
	if err != nil {
		return judgeRequest{}, err
	}
	memoryLimitMB, err := parsePositiveInt(r.FormValue("memory_limit_mb"), int(s.cfg.DefaultMemoryLimitBytes>>20), "memory_limit_mb")
	if err != nil {
		return judgeRequest{}, err
	}

	return judgeRequest{
		Language:         language,
		SourceName:       header.Filename,
		Source:           source,
		Stdin:            r.FormValue("stdin"),
		TimeLimit:        time.Duration(timeLimit) * time.Millisecond,
		MemoryLimitBytes: int64(memoryLimitMB) << 20,
	}, nil
}

func findSourceFile(r *http.Request) (multipart.File, *multipart.FileHeader, error) {
	for _, key := range []string{"file", "source"} {
		file, header, err := r.FormFile(key)
		if err == nil {
			return file, header, nil
		}
		if !errors.Is(err, http.ErrMissingFile) {
			return nil, nil, err
		}
	}
	return nil, nil, errors.New("source file is required in form field \"file\" or \"source\"")
}

func parsePositiveInt(raw string, fallback int, field string) (int, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed <= 0 {
		return 0, statusError{status: http.StatusBadRequest, msg: fmt.Sprintf("%s must be a positive integer", field)}
	}
	return parsed, nil
}

func writeStatusError(w http.ResponseWriter, err error) {
	var statusErr statusError
	if errors.As(err, &statusErr) {
		writeJSON(w, statusErr.status, errorResponse{Error: statusErr.msg})
		return
	}
	writeJSON(w, http.StatusInternalServerError, errorResponse{Error: err.Error()})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
