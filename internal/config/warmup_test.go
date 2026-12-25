package config

import (
	"strings"
	"testing"
	"time"
)

func TestWarmupResolution(t *testing.T) {
	home := isolate(t)
	t.Setenv(WarmupModeEnv, "")
	t.Setenv(WarmupTimeoutEnv, "")
	got := func() (string, time.Duration, string, string) {
		c, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		m, d := c.WarmupSettings()
		ms, ts := c.WarmupSources()
		return m, d, ms, ts
	}
	if m, d, ms, ts := got(); m != "auto" || d != 120*time.Second || ms != "default" || ts != "default" {
		t.Errorf("defaults: %q %v %q %q", m, d, ms, ts)
	}
	// the plugin options apply when the keys are unset
	t.Setenv(WarmupModeEnv, " ON ")
	t.Setenv(WarmupTimeoutEnv, "30.4")
	if m, d, ms, ts := got(); m != "on" || d != 30*time.Second || ms != "plugin setting" || ts != "plugin setting" {
		t.Errorf("plugin: %q %v %q %q", m, d, ms, ts)
	}
	// bad plugin values are ignored
	for _, bad := range []string{"9", "901", "abc", "NaN", "-30", ""} {
		t.Setenv(WarmupTimeoutEnv, bad)
		if _, d, _, ts := got(); d != 120*time.Second || ts != "default" {
			t.Errorf("timeout env %q: %v %q", bad, d, ts)
		}
	}
	for _, bad := range []string{"maybe", "true", "0"} {
		t.Setenv(WarmupModeEnv, bad)
		if m, _, ms, _ := got(); m != "auto" || ms != "default" {
			t.Errorf("mode env %q: %q %q", bad, m, ms)
		}
	}
	// a config key wins over the plugin option
	t.Setenv(WarmupModeEnv, "on")
	t.Setenv(WarmupTimeoutEnv, "30")
	writeConfig(t, home, `{"warmup":{"mode":"Off","timeout_s":45}}`)
	if m, d, ms, ts := got(); m != "off" || d != 45*time.Second || ms != "file" || ts != "file" {
		t.Errorf("file: %q %v %q %q", m, d, ms, ts)
	}
	// each key on its own
	writeConfig(t, home, `{"warmup":{"mode":"off"}}`)
	if m, d, ms, ts := got(); m != "off" || d != 30*time.Second || ms != "file" || ts != "plugin setting" {
		t.Errorf("mixed: %q %v %q %q", m, d, ms, ts)
	}
}

func TestWarmupValidation(t *testing.T) {
	home := isolate(t)
	for body, want := range map[string]string{
		`{"warmup":{"mode":"sometimes"}}`: "warmup.mode",
		`{"warmup":{"timeout_s":5}}`:      "warmup.timeout_s",
		`{"warmup":{"timeout_s":901}}`:    "warmup.timeout_s",
		`{"warmup":{"timeout_s":-1}}`:     "warmup.timeout_s",
	} {
		writeConfig(t, home, body)
		if _, err := Load(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", body, err)
		}
	}
	for _, ok := range []string{`{"warmup":{"mode":"auto","timeout_s":10}}`, `{"warmup":{"mode":"on","timeout_s":900}}`, `{"warmup":{}}`} {
		writeConfig(t, home, ok)
		if _, err := Load(); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
}

func TestWarmupKeysAreSettableAndChecked(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{}`)
	if _, err := Set([]Assignment{{"warmup.mode", "off"}, {"warmup.timeout_s", "45"}}); err != nil {
		t.Fatal(err)
	}
	for _, a := range []Assignment{{"warmup.mode", "sometimes"}, {"warmup.timeout_s", "5"}, {"warmup.timeout_s", "901"}, {"warmup.timeout_s", "abc"}} {
		if _, err := Set([]Assignment{a}); err == nil {
			t.Errorf("%v accepted", a)
		}
	}
}
