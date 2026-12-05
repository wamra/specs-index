package provider

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
)

// The cloud gate: text only leaves this machine when the user allowed it.
// Every caller that sends document text decides with these two functions.

// LeavesMachine reports whether provider name at base sends text off this
// machine: bedrock, anthropic and anything unknown always, Ollama and
// OpenAI-compatible servers unless base is on a loopback host.
func LeavesMachine(name, base string) bool {
	switch name {
	case Ollama, OpenAI:
		return !Loopback(base)
	}
	return true
}

// Loopback reports whether base names this machine: localhost, an address in
// 127.0.0.0/8, or ::1.
func Loopback(base string) bool {
	base, _ = WithScheme(base)
	u, err := url.Parse(base)
	if err != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// LocalRedirectsOnly makes hc refuse a redirect to another host than this
// machine, with an error matching refused: a local endpoint must not be able
// to bounce the document text elsewhere.
func LocalRedirectsOnly(hc *http.Client, refused error) {
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if !Loopback(req.URL.String()) {
			return fmt.Errorf("%w: redirect to %s refused", refused, req.URL.Redacted())
		}
		if len(via) >= 10 {
			return errors.New("stopped after 10 redirects")
		}
		return nil
	}
}
