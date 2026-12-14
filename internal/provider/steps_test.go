package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

// Reusable steps for generator and embedder scenarios.

// Response levels a provider can answer with.
const (
	respOK        = "ok"
	respAuth      = "auth"
	respDown      = "down"
	respItem      = "item"
	respMalformed = "malformed"
	respTimeout   = "timeout"
)

// givenHTTPAnswer starts a server that answers every request with the kind of
// response; "timeout" blocks until the client gives up.
func givenHTTPAnswer(t *testing.T, kind, okBody string) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) // the server notices a closed connection only after the body is read
		switch kind {
		case respOK:
			fmt.Fprint(w, okBody)
		case respAuth:
			w.WriteHeader(http.StatusUnauthorized)
		case respDown:
			w.WriteHeader(http.StatusInternalServerError)
		case respItem:
			w.WriteHeader(http.StatusBadRequest)
		case respMalformed:
			fmt.Fprint(w, "this is not json")
		case respTimeout:
			<-r.Context().Done()
		}
	}))
	t.Cleanup(s.Close)
	return s
}

// fakeConverse is a Bedrock Converse client with a scripted answer.
type fakeConverse struct {
	fn    func(ctx context.Context) (*bedrockruntime.ConverseOutput, error)
	calls int
}

func (f *fakeConverse) Converse(ctx context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	f.calls++
	return f.fn(ctx)
}

func converseText(text string) *bedrockruntime.ConverseOutput {
	return &bedrockruntime.ConverseOutput{
		Output:     &types.ConverseOutputMemberMessage{Value: types.Message{Role: types.ConversationRoleAssistant, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: text}}}},
		StopReason: types.StopReasonEndTurn,
	}
}

// givenConverse scripts a Bedrock answer of the given kind.
func givenConverse(kind string) *fakeConverse {
	return &fakeConverse{fn: func(ctx context.Context) (*bedrockruntime.ConverseOutput, error) {
		switch kind {
		case respOK:
			return converseText("answer"), nil
		case respAuth:
			return nil, &apiErr{"AccessDeniedException", "no"}
		case respDown:
			return nil, &apiErr{"InternalServerException", "boom"}
		case respItem:
			return nil, &apiErr{"ModelErrorException", "bad input"}
		case respMalformed:
			return &bedrockruntime.ConverseOutput{}, nil
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}}
}

// whenGenerate asks g one question.
func whenGenerate(g Generator) (GenResult, error) {
	return g.Generate(context.Background(), GenRequest{System: "sys", User: "usr", MaxTokens: 10})
}

// thenErrorClass checks err against the class a response kind must map to.
func thenErrorClass(t *testing.T, kind string, err error) {
	t.Helper()
	want := map[string]error{respAuth: ErrAuth, respDown: ErrDown, respItem: ErrItem, respMalformed: ErrMalformed, respTimeout: ErrItem}[kind]
	if kind == respOK {
		if err != nil {
			t.Fatalf("ok answer failed: %v", err)
		}
		return
	}
	if !errors.Is(err, want) {
		t.Fatalf("%s: err = %v, want class %v", kind, err, want)
	}
	if kind == respTimeout {
		var ie *ItemError
		if !errors.As(err, &ie) || ie.Reason != "timeout" {
			t.Fatalf("timeout: err = %v, want item error \"timeout\"", err)
		}
	}
	if (kind == respAuth || kind == respDown) && !IsSystemic(err) {
		t.Fatalf("%s must be systemic: %v", kind, err)
	}
	if kind == respMalformed && IsSystemic(err) {
		t.Fatalf("malformed must be bisectable, not systemic: %v", err)
	}
}

const shortTimeout = 30 * time.Millisecond
