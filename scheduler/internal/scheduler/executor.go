package scheduler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

type judgeContainer struct {
	ID   string
	Port string
}

type judgeRunRequest struct {
	Cmd []judgeCommand `json:"cmd"`
}

type judgeCommand struct {
	Args            []string       `json:"args"`
	Env             []string       `json:"env,omitempty"`
	Files           []any          `json:"files,omitempty"`
	CPULimit        int64          `json:"cpuLimit,omitempty"`
	ClockLimit      int64          `json:"clockLimit,omitempty"`
	MemoryLimit     int64          `json:"memoryLimit,omitempty"`
	ProcLimit       int            `json:"procLimit,omitempty"`
	CopyIn          map[string]any `json:"copyIn,omitempty"`
	CopyOut         []string       `json:"copyOut,omitempty"`
	CopyOutCached   []string       `json:"copyOutCached,omitempty"`
	CopyOutMax      int64          `json:"copyOutMax,omitempty"`
	CopyOutTruncate bool           `json:"copyOutTruncate,omitempty"`
}

type judgeRunResult struct {
	Status     string            `json:"status"`
	Error      string            `json:"error,omitempty"`
	ExitStatus int               `json:"exitStatus"`
	Time       int64             `json:"time"`
	Memory     int64             `json:"memory"`
	RunTime    int64             `json:"runTime"`
	Files      map[string]string `json:"files,omitempty"`
	FileIDs    map[string]string `json:"fileIds,omitempty"`
}

type judgeClient struct {
	baseURL    string
	httpClient *http.Client
}

func (s *server) executeJudge(ctx context.Context, spec LanguageSpec, request judgeRequest) (judgeResponse, error) {
	response := judgeResponse{
		Language:   spec.Name,
		Image:      spec.Image,
		SourceName: request.SourceName,
	}

	startupCtx, cancelStartup := context.WithTimeout(ctx, s.cfg.StartupTimeout)
	defer cancelStartup()

	container, err := startJudgeContainer(startupCtx, s.cfg.DockerBinary, spec.Image)
	if err != nil {
		return response, err
	}
	defer stopJudgeContainer(context.Background(), s.cfg.DockerBinary, container.ID)

	client := judgeClient{
		baseURL:    fmt.Sprintf("http://127.0.0.1:%s", container.Port),
		httpClient: s.httpClient,
	}
	if err := waitForJudge(startupCtx, client); err != nil {
		return response, err
	}

	var cleanupIDs []string
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		for _, fileID := range cleanupIDs {
			_ = client.deleteFile(cleanupCtx, fileID)
		}
	}()

	if spec.NeedsCompile {
		compileResults, err := client.run(ctx, buildCompileRequest(s.cfg, spec, request))
		if err != nil {
			return response, fmt.Errorf("compile with %s: %w", spec.Image, err)
		}
		if len(compileResults) != 1 {
			return response, fmt.Errorf("compile returned %d results", len(compileResults))
		}
		response.Compile = toPhaseResult(compileResults[0])

		binaryID := compileResults[0].FileIDs[spec.BinaryName]
		if binaryID != "" {
			cleanupIDs = append(cleanupIDs, binaryID)
		}
		if compileResults[0].Status != "Accepted" || compileResults[0].ExitStatus != 0 {
			return response, nil
		}
		if binaryID == "" {
			return response, fmt.Errorf("compile finished without cached binary %q", spec.BinaryName)
		}

		runResults, err := client.run(ctx, buildRunRequest(s.cfg, spec, request, binaryID))
		if err != nil {
			return response, fmt.Errorf("run compiled program: %w", err)
		}
		if len(runResults) != 1 {
			return response, fmt.Errorf("run returned %d results", len(runResults))
		}
		response.Run = toPhaseResult(runResults[0])
		return response, nil
	}

	runResults, err := client.run(ctx, buildRunRequest(s.cfg, spec, request, ""))
	if err != nil {
		return response, fmt.Errorf("run interpreted program: %w", err)
	}
	if len(runResults) != 1 {
		return response, fmt.Errorf("run returned %d results", len(runResults))
	}
	response.Run = toPhaseResult(runResults[0])
	return response, nil
}

func startJudgeContainer(ctx context.Context, dockerBinary string, image string) (judgeContainer, error) {
	cmd := exec.CommandContext(ctx, dockerBinary, "run", "-d", "--rm", "--privileged", "--shm-size=256m", "-p", "127.0.0.1::5050", image)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return judgeContainer{}, fmt.Errorf("docker run %s: %w: %s", image, err, strings.TrimSpace(string(output)))
	}

	containerID := strings.TrimSpace(string(output))
	port, err := inspectJudgePort(ctx, dockerBinary, containerID)
	if err != nil {
		stopJudgeContainer(context.Background(), dockerBinary, containerID)
		return judgeContainer{}, err
	}

	return judgeContainer{ID: containerID, Port: port}, nil
}

func inspectJudgePort(ctx context.Context, dockerBinary string, containerID string) (string, error) {
	format := `{{(index (index .NetworkSettings.Ports "5050/tcp") 0).HostPort}}`
	cmd := exec.CommandContext(ctx, dockerBinary, "inspect", "-f", format, containerID)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker inspect %s: %w: %s", containerID, err, strings.TrimSpace(string(output)))
	}
	port := strings.TrimSpace(string(output))
	if port == "" {
		return "", fmt.Errorf("docker inspect %s returned empty host port", containerID)
	}
	return port, nil
}

func stopJudgeContainer(ctx context.Context, dockerBinary string, containerID string) {
	if containerID == "" {
		return
	}
	cmd := exec.CommandContext(ctx, dockerBinary, "stop", "-t", "1", containerID)
	_, _ = cmd.CombinedOutput()
}

func waitForJudge(ctx context.Context, client judgeClient) error {
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()

	for {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, client.baseURL+"/version", nil)
		if err != nil {
			return fmt.Errorf("build version request: %w", err)
		}
		response, err := client.httpClient.Do(request)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return nil
			}
		}

		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for go-judge: %w", ctx.Err())
		case <-ticker.C:
		}
	}
}

func (c judgeClient) run(ctx context.Context, request judgeRunRequest) ([]judgeRunResult, error) {
	body, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("marshal run request: %w", err)
	}

	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/run", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build run request: %w", err)
	}
	httpRequest.Header.Set("Content-Type", "application/json")

	response, err := c.httpClient.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("post /run: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		payload, _ := io.ReadAll(response.Body)
		return nil, fmt.Errorf("/run returned %s: %s", response.Status, strings.TrimSpace(string(payload)))
	}

	var results []judgeRunResult
	if err := json.NewDecoder(response.Body).Decode(&results); err != nil {
		return nil, fmt.Errorf("decode run response: %w", err)
	}
	return results, nil
}

func (c judgeClient) deleteFile(ctx context.Context, fileID string) error {
	if fileID == "" {
		return nil
	}
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodDelete, c.baseURL+"/file/"+fileID, nil)
	if err != nil {
		return err
	}
	response, err := c.httpClient.Do(httpRequest)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode >= 300 {
		return fmt.Errorf("delete /file/%s returned %s", fileID, response.Status)
	}
	return nil
}

func buildCompileRequest(cfg Config, spec LanguageSpec, request judgeRequest) judgeRunRequest {
	memoryLimit := request.MemoryLimitBytes
	if memoryLimit < 512<<20 {
		memoryLimit = 512 << 20
	}

	return judgeRunRequest{
		Cmd: []judgeCommand{{
			Args:            append([]string(nil), spec.CompileArgs...),
			Env:             []string{"PATH=/usr/bin:/bin"},
			Files:           standardFiles("", cfg.MaxOutputBytes),
			CPULimit:        int64((10 * time.Second).Nanoseconds()),
			ClockLimit:      int64((20 * time.Second).Nanoseconds()),
			MemoryLimit:     memoryLimit,
			ProcLimit:       50,
			CopyIn:          map[string]any{spec.SourceName: map[string]string{"content": string(request.Source)}},
			CopyOut:         []string{"stdout", "stderr"},
			CopyOutCached:   []string{spec.BinaryName},
			CopyOutMax:      cfg.MaxBinaryBytes,
			CopyOutTruncate: true,
		}},
	}
}

func buildRunRequest(cfg Config, spec LanguageSpec, request judgeRequest, binaryID string) judgeRunRequest {
	copyIn := make(map[string]any)
	if spec.NeedsCompile {
		copyIn[spec.BinaryName] = map[string]string{"fileId": binaryID}
	} else {
		copyIn[spec.SourceName] = map[string]string{"content": string(request.Source)}
	}

	return judgeRunRequest{
		Cmd: []judgeCommand{{
			Args:            append([]string(nil), spec.RunArgs...),
			Env:             []string{"PATH=/usr/bin:/bin"},
			Files:           standardFiles(request.Stdin, cfg.MaxOutputBytes),
			CPULimit:        int64(request.TimeLimit.Nanoseconds()),
			ClockLimit:      int64((request.TimeLimit * 2).Nanoseconds()),
			MemoryLimit:     request.MemoryLimitBytes,
			ProcLimit:       50,
			CopyIn:          copyIn,
			CopyOut:         []string{"stdout", "stderr"},
			CopyOutMax:      cfg.MaxOutputBytes,
			CopyOutTruncate: true,
		}},
	}
}

func standardFiles(stdin string, maxOutputBytes int64) []any {
	return []any{
		map[string]string{"content": stdin},
		map[string]any{"name": "stdout", "max": maxOutputBytes},
		map[string]any{"name": "stderr", "max": maxOutputBytes},
	}
}

func toPhaseResult(result judgeRunResult) *phaseResult {
	phase := &phaseResult{
		Status:      result.Status,
		ExitStatus:  result.ExitStatus,
		TimeNS:      result.Time,
		RunTimeNS:   result.RunTime,
		MemoryBytes: result.Memory,
		Error:       result.Error,
		FileIDs:     result.FileIDs,
	}
	if result.Files != nil {
		phase.Stdout = result.Files["stdout"]
		phase.Stderr = result.Files["stderr"]
	}
	return phase
}
