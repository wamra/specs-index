package readers

import (
	"context"
	"fmt"

	"github.com/wamra/specs-index/internal/readers/docx"
	"github.com/wamra/specs-index/internal/readers/pdftext"
	"github.com/wamra/specs-index/internal/textdoc"
)

// RenderVersion identifies how the derived text of non-text formats is made.
// It goes up whenever the same file would give other text, so the indexer
// reads such documents again.
const RenderVersion = 1

// MaxRendered bounds the size of a file of a non-text format.
const MaxRendered = 100 << 20

// Renderer is a Reader of a format that is not text. The indexer first makes
// the derived text of a file (see internal/textdoc) and hands that, not the
// file's bytes, to Read and Entities; every line and byte offset of the
// document refers to it.
type Renderer interface {
	Reader
	// Render makes the derived text of the file with this content. name is
	// the file's name. An error of ctx is returned as it is; every other
	// error says why the file cannot be read.
	Render(ctx context.Context, name string, data []byte) (*textdoc.Document, error)
}

type wordReader struct{ markdownReader }

func (wordReader) Extensions() []string { return []string{".docx"} }

func (wordReader) Render(ctx context.Context, name string, data []byte) (doc *textdoc.Document, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			doc, err = nil, fmt.Errorf("%w: the Word document cannot be parsed", textdoc.ErrCorrupt)
		}
	}()
	return docx.Read(name, data)
}

type pdfReader struct{ markdownReader }

func (pdfReader) Extensions() []string { return []string{".pdf"} }

func (pdfReader) Render(ctx context.Context, name string, data []byte) (*textdoc.Document, error) {
	return pdftext.Read(ctx, name, data)
}
