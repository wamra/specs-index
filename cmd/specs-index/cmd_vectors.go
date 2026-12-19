package main

import (
	"context"
	"io"

	"github.com/wamra/specs-index/internal/api"
)

// cmdVectors prints a sample of the stored vectors, reduced by PCA, as JSON.
// It only reads the index database; the projection basis goes to <db>.pca.
func cmdVectors(args []string, out, errw io.Writer) int {
	var c common
	var o api.VectorsOptions
	fs := newFlags("vectors", errw, &c)
	fs.IntVar(&o.Limit, "limit", api.DefaultVectorsLimit, "most points returned (1 to 200000); a larger index gives an evenly spread sample")
	fs.IntVar(&o.Dims, "dims", api.DefaultVectorsDims, "coordinates per point (1 to 32)")
	pos, code := parseInterspersed(fs, args)
	if code >= 0 {
		return code
	}
	if len(pos) != 0 {
		return usageErr(errw, "vectors takes no arguments")
	}
	if !c.json {
		return usageErr(errw, "vectors: the result is JSON only; pass --json")
	}
	st, _, err := c.openExisting()
	if err != nil {
		return fail(errw, err)
	}
	defer st.Close()
	r, err := api.Vectors(context.Background(), st, o)
	if err != nil {
		return fail(errw, err)
	}
	return printJSON(out, r)
}
