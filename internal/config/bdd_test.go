package config

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Scenarios of features/time_limit.feature and features/model_readiness.feature
// that are about settings.

// givenWorkSettings writes the config key (empty: none) and sets the plugin
// setting (empty: unset), and returns the worker limit and its source.
func whenWorkLimitIsRead(t *testing.T, key, plugin string) (int, string) {
	t.Helper()
	home := isolate(t)
	t.Setenv(WorkMinutesEnv, plugin)
	if key != "" {
		writeConfig(t, home, fmt.Sprintf(`{"index":{"auto_work_s":%s}}`, key))
	}
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	x := c.IndexFor(home)
	return x.Work, x.WorkSource
}

func thenWorkLimit(t *testing.T, gotS int, gotSrc string, wantS int, wantSrc string) {
	t.Helper()
	if gotS != wantS || gotSrc != wantSrc {
		t.Errorf("worker limit %d s from %q, want %d s from %q", gotS, gotSrc, wantS, wantSrc)
	}
}

func TestBDDTimeLimitSettings(t *testing.T) {
	t.Run("S-limit-10 The worker limit comes from the config key, then the plugin setting, then the default", func(t *testing.T) {
		for _, tc := range []struct {
			key, plugin string
			seconds     int
			source      string
		}{
			{"", "", 600, "default"},
			{"", "3", 180, "plugin setting"},
			{"", "2.5", 150, "plugin setting"},
			{"67", "", 67, "file"},
			{"67", "3", 67, "file"},
			{"0", "3", 180, "plugin setting"},
		} {
			t.Run(fmt.Sprintf("key %q plugin %q", tc.key, tc.plugin), func(t *testing.T) {
				s, src := whenWorkLimitIsRead(t, tc.key, tc.plugin)
				thenWorkLimit(t, s, src, tc.seconds, tc.source)
			})
		}
	})

	t.Run("S-limit-11 A bad plugin setting is ignored", func(t *testing.T) {
		for _, bad := range []string{"0", "0.5", "-3", "abc", "999", "240.5", "NaN", "10m"} {
			t.Run(bad, func(t *testing.T) {
				s, src := whenWorkLimitIsRead(t, "", bad)
				thenWorkLimit(t, s, src, 600, WorkFromDefault)
			})
		}
	})
}

// whenWarmupIsRead returns the warm-up settings and their sources for a config
// file body and plugin settings.
func whenWarmupIsRead(t *testing.T, file, mode, limit string) (m string, d time.Duration, ms, ts string) {
	t.Helper()
	home := isolate(t)
	t.Setenv(WarmupModeEnv, mode)
	t.Setenv(WarmupTimeoutEnv, limit)
	writeConfig(t, home, file)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	m, d = c.WarmupSettings()
	ms, ts = c.WarmupSources()
	return
}

func TestBDDWarmupSettings(t *testing.T) {
	t.Run("S-ready-15 The warm-up setting comes from the config key, then the plugin setting, then the default", func(t *testing.T) {
		for _, tc := range []struct {
			file, mode, limit string
			wantMode          string
			modeSource        string
			wantLimit         int
			limitSource       string
		}{
			{`{}`, "", "", "auto", "default", 120, "default"},
			{`{}`, "on", "30", "on", "plugin setting", 30, "plugin setting"},
			{`{"warmup":{"mode":"off","timeout_s":45}}`, "on", "30", "off", "file", 45, "file"},
			{`{"warmup":{"mode":"off"}}`, "on", "30", "off", "file", 30, "plugin setting"},
			{`{}`, "maybe", "5", "auto", "default", 120, "default"},
		} {
			t.Run(tc.file+" "+tc.mode+" "+tc.limit, func(t *testing.T) {
				m, d, ms, ts := whenWarmupIsRead(t, tc.file, tc.mode, tc.limit)
				if m != tc.wantMode || ms != tc.modeSource {
					t.Errorf("mode %q from %q, want %q from %q", m, ms, tc.wantMode, tc.modeSource)
				}
				if d != time.Duration(tc.wantLimit)*time.Second || ts != tc.limitSource {
					t.Errorf("limit %v from %q, want %d s from %q", d, ts, tc.wantLimit, tc.limitSource)
				}
			})
		}
	})

	t.Run("S-ready-16 The warm-up keys reject values that make no sense", func(t *testing.T) {
		for file, key := range map[string]string{
			`{"warmup":{"mode":"sometimes"}}`: "warmup.mode",
			`{"warmup":{"timeout_s":5}}`:      "warmup.timeout_s",
			`{"warmup":{"timeout_s":901}}`:    "warmup.timeout_s",
		} {
			t.Run(file, func(t *testing.T) {
				home := isolate(t)
				writeConfig(t, home, file)
				if _, err := Load(); err == nil || !strings.Contains(err.Error(), key) {
					t.Errorf("Load: %v, want a refusal naming %s", err, key)
				}
			})
		}
	})
}
