// Package readers is the one registry of document readers, keyed by file
// extension. The indexer asks it which files it can read, how to read them
// and what kind of document they are; it knows no format by name. A new format
// is added by registering a Reader in Default, one that is not text a
// Renderer, and nothing in the indexer changes.
package readers

import (
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/wamra/specs-index/internal/blocks"
	"github.com/wamra/specs-index/internal/gherkin"
	"github.com/wamra/specs-index/internal/markdown"
	"github.com/wamra/specs-index/internal/model"
)

// Reader turns the bytes of one file into the index's two views of it.
type Reader interface {
	// Extensions lists the lower-case file extensions the reader handles,
	// each with its leading dot (".md").
	Extensions() []string
	// Kind is the document kind stored in documents.type when the file does
	// not name its own type: "document" or "feature".
	Kind() string
	// Read returns the block tree: every heading, paragraph, list item,
	// table, code block and front matter with line and byte spans, grouped
	// into sections. This is the input of every later stage.
	Read(path string, src []byte) (*blocks.Tree, error)
	// Entities returns the entities, links and duplicate-ID notes the file
	// defines. This is the current extraction (IDs at heading starts and in
	// the first table column, Gherkin scenarios); it is the extension point
	// where a detector working on the block tree replaces it. types maps
	// ID prefixes to entity types for Markdown.
	Entities(path string, src []byte, types map[string]string) (model.Doc, error)
}

// Registry maps extensions to readers.
type Registry struct {
	mu    sync.RWMutex
	byExt map[string]Reader
}

// New returns an empty registry.
func New() *Registry { return &Registry{byExt: map[string]Reader{}} }

// Register adds r for each of its extensions; a later registration for the
// same extension replaces the earlier one.
func (g *Registry) Register(r Reader) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, e := range r.Extensions() {
		g.byExt[strings.ToLower(e)] = r
	}
}

// For returns the reader for a file name or path, by its extension.
func (g *Registry) For(name string) (Reader, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()
	r, ok := g.byExt[strings.ToLower(filepath.Ext(name))]
	return r, ok
}

// Supported reports whether a reader is registered for the file name. Files a
// pattern matches for which this is false are counted as "no reader yet".
func (g *Registry) Supported(name string) bool {
	_, ok := g.For(name)
	return ok
}

// Extensions returns the registered extensions, sorted.
func (g *Registry) Extensions() []string {
	g.mu.RLock()
	defer g.mu.RUnlock()
	out := make([]string, 0, len(g.byExt))
	for e := range g.byExt {
		out = append(out, e)
	}
	sort.Strings(out)
	return out
}

// Default is the registry the indexer uses.
var Default = New()

func init() {
	Default.Register(markdownReader{})
	Default.Register(gherkinReader{})
	Default.Register(wordReader{})
	Default.Register(pdfReader{})
}

// RenderedExtensions returns the registered extensions of the formats that
// are not text, sorted.
func RenderedExtensions() []string {
	var out []string
	for _, e := range Default.Extensions() {
		if r, ok := Default.For("x" + e); ok {
			if _, is := r.(Renderer); is {
				out = append(out, e)
			}
		}
	}
	return out
}

// For, Supported and Extensions use Default.
func For(name string) (Reader, bool) { return Default.For(name) }
func Supported(name string) bool     { return Default.Supported(name) }
func Extensions() []string           { return Default.Extensions() }

type markdownReader struct{}

func (markdownReader) Extensions() []string { return []string{".md"} }
func (markdownReader) Kind() string         { return "document" }
func (markdownReader) Read(path string, src []byte) (*blocks.Tree, error) {
	return markdown.ReadTree(path, src), nil
}
func (markdownReader) Entities(path string, src []byte, types map[string]string) (model.Doc, error) {
	return markdown.Parse(path, src, types)
}

type gherkinReader struct{}

func (gherkinReader) Extensions() []string { return []string{".feature"} }
func (gherkinReader) Kind() string         { return "feature" }
func (gherkinReader) Read(path string, src []byte) (*blocks.Tree, error) {
	return gherkin.ReadTree(path, src), nil
}
func (gherkinReader) Entities(path string, src []byte, _ map[string]string) (model.Doc, error) {
	return gherkin.Parse(path, src)
}
