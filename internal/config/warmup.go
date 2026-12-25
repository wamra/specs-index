package config

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

// Warmup is the "warmup" section: whether a model is loaded before an
// automatic run uses it. Mode is auto (only a model that is installed but not
// loaded), on (always) or off (never); TimeoutS is how long loading may take.
// The zero value means the defaults, or the plugin options when set.
type Warmup struct {
	Mode     string `json:"mode,omitempty"`
	TimeoutS int    `json:"timeout_s,omitempty"`
}

// Warm-up defaults and bounds.
const (
	WarmupAuto            = "auto"
	WarmupOn              = "on"
	WarmupOff             = "off"
	DefaultWarmupMode     = WarmupAuto
	DefaultWarmupTimeoutS = 120
	MinWarmupTimeoutS     = 10
	MaxWarmupTimeoutS     = 900
)

// WarmupModes lists the values of warmup.mode.
var WarmupModes = []string{WarmupAuto, WarmupOn, WarmupOff}

// Variables Claude Code sets from the plugin options model_warmup and
// model_warmup_timeout_seconds; the worker the hook starts inherits them.
const (
	WarmupModeEnv     = "CLAUDE_PLUGIN_OPTION_MODEL_WARMUP"
	WarmupTimeoutEnv  = "CLAUDE_PLUGIN_OPTION_MODEL_WARMUP_TIMEOUT_SECONDS"
	warmupFromFile    = "file"
	warmupFromPlugin  = "plugin setting"
	warmupFromDefault = "default"
)

func (c Config) validateWarmup() error {
	w := c.Warmup
	if w.Mode != "" && !contains(WarmupModes, w.Mode) {
		return fmt.Errorf("warmup.mode %q: want %s", w.Mode, strings.Join(WarmupModes, ", "))
	}
	if n := w.TimeoutS; n != 0 && (n < MinWarmupTimeoutS || n > MaxWarmupTimeoutS) {
		return fmt.Errorf("warmup.timeout_s %d: want 0 (the default) or %d to %d", n, MinWarmupTimeoutS, MaxWarmupTimeoutS)
	}
	return nil
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// warmupMode resolves warmup.mode and says where it comes from: the config
// key wins over the plugin option, which wins over the default. A plugin
// option that is not one of the modes is ignored.
func (c Config) warmupMode() (string, string) {
	if c.Warmup.Mode != "" {
		return c.Warmup.Mode, warmupFromFile
	}
	if v := strings.ToLower(strings.TrimSpace(os.Getenv(WarmupModeEnv))); contains(WarmupModes, v) {
		return v, warmupFromPlugin
	}
	return DefaultWarmupMode, warmupFromDefault
}

// warmupTimeout resolves warmup.timeout_s the same way; the plugin option is
// a number of seconds, rounded, and ignored outside 10 to 900.
func (c Config) warmupTimeout() (int, string) {
	if c.Warmup.TimeoutS != 0 {
		return c.Warmup.TimeoutS, warmupFromFile
	}
	if f, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(WarmupTimeoutEnv)), 64); err == nil && !math.IsNaN(f) && f >= MinWarmupTimeoutS && f <= MaxWarmupTimeoutS {
		return int(math.Round(f)), warmupFromPlugin
	}
	return DefaultWarmupTimeoutS, warmupFromDefault
}

// WarmupSettings is the warm-up mode (auto, on or off) and the longest a
// model load may take.
func (c Config) WarmupSettings() (mode string, timeout time.Duration) {
	m, _ := c.warmupMode()
	s, _ := c.warmupTimeout()
	return m, time.Duration(s) * time.Second
}

// WarmupSources says where the mode and the time limit come from: "file",
// "plugin setting" or "default".
func (c Config) WarmupSources() (mode, timeout string) {
	_, mode = c.warmupMode()
	_, timeout = c.warmupTimeout()
	return mode, timeout
}
