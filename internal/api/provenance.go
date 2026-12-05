package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// SpanInfo is the verbatim statement of a requirement in its file: 1-based
// lines and 0-based byte offsets (End exclusive) into the file as stored.
type SpanInfo struct {
	StartLine int `json:"start_line"`
	EndLine   int `json:"end_line"`
	StartByte int `json:"start_byte"`
	EndByte   int `json:"end_byte"`
}

// AttrInfo is one attribute of an entity: the text as written (Raw), its
// normalised value for status, priority, kind and verification (Value, empty
// when the value is not in the vocabulary), where it was read, and whether the
// document states it (explicit) or it was worked out (derived).
type AttrInfo struct {
	Raw        string `json:"raw"`
	Value      string `json:"value"`
	Provenance string `json:"provenance"`
	Line       int    `json:"line"`
	StartByte  int    `json:"start_byte"`
	EndByte    int    `json:"end_byte"`
}

// LinkCell is the raw text of a link column or field line (traces, parent,
// depends_on), kept with its span for link extraction.
type LinkCell struct {
	Name       string `json:"name"`
	Raw        string `json:"raw"`
	Provenance string `json:"provenance"`
	Line       int    `json:"line"`
	StartByte  int    `json:"start_byte"`
	EndByte    int    `json:"end_byte"`
}

// Provenance is how an entity was identified and where its statement is.
//
// AuthorID is the ID the author wrote ("" for a requirement found by rule);
// IDSource is declared (the document wrote an ID) or generated (it has none, so the key was minted);
// DetectedBy is declared (an author ID in a defining position, or a scenario)
// or rule (a keyword or pattern only) and Rule names the rule. An entity whose
// author ID was already taken keeps IDSource declared and AuthorID, and has a minted key (GEN-...) different from AuthorID.
type Provenance struct {
	AuthorID    string              `json:"author_id"`
	IDSource    string              `json:"id_source"`
	DetectedBy  string              `json:"detected_by"`
	Rule        string              `json:"rule"`
	SectionPath []string            `json:"section_path"`
	Span        *SpanInfo           `json:"span"`
	Attributes  map[string]AttrInfo `json:"attributes"`
}

func (p *Provenance) fill(authorID sql.NullString, source, by, rule, path string, sl, el, sb, eb sql.NullInt64) {
	p.AuthorID, p.IDSource, p.DetectedBy, p.Rule = authorID.String, source, by, rule
	p.SectionPath = []string{}
	_ = json.Unmarshal([]byte(path), &p.SectionPath)
	if p.SectionPath == nil {
		p.SectionPath = []string{}
	}
	if sb.Valid && eb.Valid {
		p.Span = &SpanInfo{StartLine: int(sl.Int64), EndLine: int(el.Int64), StartByte: int(sb.Int64), EndByte: int(eb.Int64)}
	}
	p.Attributes = map[string]AttrInfo{}
}

const provenanceCols = `e.author_id, e.id_source, e.detected_by, e.detect_rule, e.section_path,
	e.span_start_line, e.span_end_line, e.span_start_byte, e.span_end_byte`

var linkNames = map[string]bool{"traces": true, "parent": true, "depends_on": true}

// loadAttrs reads the attribute rows of an entity into p (links separately).
func loadAttrs(ctx context.Context, db *sql.DB, entityID int64, p *Provenance) ([]LinkCell, error) {
	rows, err := db.QueryContext(ctx, `SELECT name, raw, norm, provenance, COALESCE(line,0), COALESCE(start_byte,-1), COALESCE(end_byte,-1)
		FROM entity_attrs WHERE entity_id = ? ORDER BY id`, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var links []LinkCell
	for rows.Next() {
		var name string
		var a AttrInfo
		if err := rows.Scan(&name, &a.Raw, &a.Value, &a.Provenance, &a.Line, &a.StartByte, &a.EndByte); err != nil {
			return nil, err
		}
		if linkNames[name] {
			links = append(links, LinkCell{Name: name, Raw: a.Raw, Provenance: a.Provenance, Line: a.Line, StartByte: a.StartByte, EndByte: a.EndByte})
			continue
		}
		if old, ok := p.Attributes[name]; ok && old.Provenance == "explicit" {
			continue // the first stated value wins
		}
		p.Attributes[name] = a
	}
	return links, rows.Err()
}

// provenanceOf reads the provenance of the entities with these keys.
func provenanceOf(ctx context.Context, db *sql.DB, keys []string) (map[string]*Provenance, error) {
	out := map[string]*Provenance{}
	if len(keys) == 0 {
		return out, nil
	}
	args := make([]any, len(keys))
	for i, k := range keys {
		args[i] = k
	}
	rows, err := db.QueryContext(ctx, `SELECT e.id, e.key, `+provenanceCols+` FROM entities e WHERE e.key IN (?`+strings.Repeat(",?", len(keys)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	ids := map[string]int64{}
	for rows.Next() {
		var id int64
		var key, source, by, rule, path string
		var author sql.NullString
		var sl, el, sb, eb sql.NullInt64
		if err := rows.Scan(&id, &key, &author, &source, &by, &rule, &path, &sl, &el, &sb, &eb); err != nil {
			rows.Close()
			return nil, err
		}
		p := &Provenance{}
		p.fill(author, source, by, rule, path, sl, el, sb, eb)
		out[key], ids[key] = p, id
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for k, p := range out {
		if _, err := loadAttrs(ctx, db, ids[k], p); err != nil {
			return nil, err
		}
	}
	return out, nil
}
