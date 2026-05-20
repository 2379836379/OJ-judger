package scheduler

import (
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr                    string
	DockerBinary            string
	StartupTimeout          time.Duration
	RequestTimeout          time.Duration
	MaxUploadBytes          int64
	MaxOutputBytes          int64
	MaxBinaryBytes          int64
	DefaultTimeLimit        time.Duration
	DefaultMemoryLimitBytes int64
	MaxWorkers              int
	MaxQueueSize            int
	Languages               map[string]LanguageSpec
}

type LanguageSpec struct {
	Name         string
	Aliases      []string
	Image        string
	SourceName   string
	BinaryName   string
	CompileArgs  []string
	RunArgs      []string
	NeedsCompile bool
}

func LoadConfigFromEnv() Config {
	cfg := Config{
		Addr:                    getEnv("SCHEDULER_ADDR", ":18080"),
		DockerBinary:            getEnv("SCHEDULER_DOCKER_BIN", "docker"),
		StartupTimeout:          getEnvDuration("SCHEDULER_STARTUP_TIMEOUT", 10*time.Second),
		RequestTimeout:          getEnvDuration("SCHEDULER_REQUEST_TIMEOUT", 45*time.Second),
		MaxUploadBytes:          getEnvInt64("SCHEDULER_MAX_UPLOAD_BYTES", 1<<20),
		MaxOutputBytes:          getEnvInt64("SCHEDULER_MAX_OUTPUT_BYTES", 64<<10),
		MaxBinaryBytes:          getEnvInt64("SCHEDULER_MAX_BINARY_BYTES", 64<<20),
		DefaultTimeLimit:        getEnvDuration("SCHEDULER_DEFAULT_TIME_LIMIT", 2*time.Second),
		DefaultMemoryLimitBytes: getEnvInt64("SCHEDULER_DEFAULT_MEMORY_LIMIT_BYTES", 256<<20),
		MaxWorkers:              maxInt(getEnvInt("SCHEDULER_MAX_WORKERS", 2), 1),
		MaxQueueSize:            maxInt(getEnvInt("SCHEDULER_MAX_QUEUE_SIZE", 16), 0),
		Languages:               defaultLanguageSpecs(),
	}

	if image := strings.TrimSpace(os.Getenv("SCHEDULER_CPP_IMAGE")); image != "" {
		overrideLanguageImage(cfg.Languages, "c++", image)
	}
	if image := strings.TrimSpace(os.Getenv("SCHEDULER_PYTHON_IMAGE")); image != "" {
		overrideLanguageImage(cfg.Languages, "python", image)
	}
	if image := strings.TrimSpace(os.Getenv("SCHEDULER_RUST_IMAGE")); image != "" {
		overrideLanguageImage(cfg.Languages, "rust", image)
	}

	return cfg
}

func defaultLanguageSpecs() map[string]LanguageSpec {
	specs := []LanguageSpec{
		{
			Name:         "c++",
			Aliases:      []string{"c++", "cpp", "cxx", "cc"},
			Image:        "oj-judger:cpp",
			SourceName:   "main.cpp",
			BinaryName:   "main",
			CompileArgs:  []string{"/usr/bin/g++", "main.cpp", "-O2", "-std=c++17", "-o", "main"},
			RunArgs:      []string{"main"},
			NeedsCompile: true,
		},
		{
			Name:         "python",
			Aliases:      []string{"python", "python3", "py"},
			Image:        "oj-judger:python",
			SourceName:   "main.py",
			RunArgs:      []string{"python3", "main.py"},
			NeedsCompile: false,
		},
		{
			Name:         "rust",
			Aliases:      []string{"rust", "rs"},
			Image:        "oj-judger:rust",
			SourceName:   "main.rs",
			BinaryName:   "main",
			CompileArgs:  []string{"/usr/bin/rustc", "main.rs", "-O", "-o", "main"},
			RunArgs:      []string{"main"},
			NeedsCompile: true,
		},
	}

	languages := make(map[string]LanguageSpec)
	for _, spec := range specs {
		for _, alias := range spec.Aliases {
			languages[alias] = spec
		}
	}

	return languages
}

func overrideLanguageImage(languages map[string]LanguageSpec, canonical string, image string) {
	spec, ok := languages[canonical]
	if !ok {
		return
	}
	spec.Image = image
	for _, alias := range spec.Aliases {
		languages[alias] = spec
	}
}

func normalizeLanguage(language string) string {
	normalized := strings.ToLower(strings.TrimSpace(language))
	switch normalized {
	case "cxx", "cc":
		return "cpp"
	case "python3":
		return "python"
	default:
		return normalized
	}
}

func lookupLanguage(languages map[string]LanguageSpec, requested string) (LanguageSpec, bool) {
	spec, ok := languages[normalizeLanguage(requested)]
	return spec, ok
}

func getEnv(key string, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func getEnvDuration(key string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	duration, err := time.ParseDuration(value)
	if err != nil {
		return fallback
	}
	return duration
}

func getEnvInt64(key string, fallback int64) int64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}

func getEnvInt(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return fallback
	}
	return parsed
}

func maxInt(a int, b int) int {
	if a > b {
		return a
	}
	return b
}
