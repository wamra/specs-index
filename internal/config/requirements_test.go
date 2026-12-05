package config

import "testing"

func TestTypesAcceptStringOrObjectWithPattern(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{"types":{"STK":"requirement","CR":{"type":"requirement","pattern":"re:CR[0-9]{4}[a-z]?"}}}`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Types["STK"] != "requirement" || c.Types["CR"] != "requirement" {
		t.Fatalf("types = %+v", c.Types)
	}
	if c.TypePatterns["CR"] != "re:CR[0-9]{4}[a-z]?" || len(c.TypePatterns) != 1 {
		t.Fatalf("patterns = %+v", c.TypePatterns)
	}
	s := c.ReqSettings()
	if p, ok := s.Registry["CR"]; !ok || p.Re == nil || !p.Re.MatchString("CR0042b") {
		t.Fatalf("registry CR = %+v", s.Registry["CR"])
	}
	if p := s.Registry["STK"]; p.Re != nil || p.Type != "requirement" {
		t.Errorf("registry STK = %+v", p)
	}
	for _, d := range []string{"BRD", "FDS", "AC"} {
		if _, ok := s.Registry[d]; !ok {
			t.Errorf("default prefix %s missing from the registry", d)
		}
	}
}

func TestTypePatternsAreValidated(t *testing.T) {
	home := isolate(t)
	for _, bad := range []string{
		`{"types":{"CR":{"type":"requirement","pattern":"CR[0-9]+"}}}`,  // no re: prefix
		`{"types":{"CR":{"type":"requirement","pattern":"re:CR[0-9"}}}`, // not a regex
		`{"types":{"CR":{"type":"bogus","pattern":"re:CR[0-9]+"}}}`,     // unknown type
		`{"types":{"CR":{"pattern":"re:CR[0-9]+"}}}`,                    // no type
		`{"types":{"CR":5}}`,                              // neither string nor object
		`{"requirements":{"columns":{"nonsense":["x"]}}}`, // unknown role
		`{"requirements":{"columns":{"statement":[""]}}}`, // empty header
	} {
		writeConfig(t, home, bad)
		if _, err := Load(); err == nil {
			t.Errorf("%s: want an error", bad)
		}
	}
}

func TestRequirementsSectionFeedsSettings(t *testing.T) {
	home := isolate(t)
	writeConfig(t, home, `{"requirements":{"strict_ids":true,"columns":{"statement":["Requirement text"],"id":["Ref"]}}}`)
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	s := c.ReqSettings()
	if !s.Strict || len(s.Columns["statement"]) != 1 || s.Columns["id"][0] != "Ref" {
		t.Errorf("settings = %+v", s)
	}
	if err := s.Validate(); err != nil {
		t.Error(err)
	}
	// the default config has neither
	writeConfig(t, home, `{}`)
	c, _ = Load()
	if s := c.ReqSettings(); s.Strict || len(s.Columns) != 0 {
		t.Errorf("default settings = %+v", s)
	}
}
