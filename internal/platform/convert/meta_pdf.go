package convert

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// inspectPDF reads the document info dictionary, the XMP streams of the catalog
// and of the pages, and the page facts. A PDF that needs a password is reported
// as encrypted, not as an error.
func inspectPDF(ctx context.Context, data []byte, info *FileInfo) error {
	pctx, err := api.ReadAndValidate(ctx, bytes.NewReader(data), pdfConf())
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		info.Encrypted, info.NeedsPassword = true, true
		fs := newFieldSet()
		fs.add(GroupSecurity, "PDF:Encrypted", true, false)
		info.Groups = fs.result()
		return nil
	}
	if err != nil {
		return unreadable(err)
	}
	if pctx.PageCount > MaxPDFPages {
		return ErrPDFTooManyPages
	}
	pages, err := pageDicts(ctx, pctx)
	if err != nil {
		return unreadable(err)
	}
	pageXMP := 0
	for _, p := range pages {
		if _, ok := p["Metadata"]; ok {
			pageXMP++
		}
	}
	// Optimizing collects the fonts; a document with none is a scan.
	if err := api.OptimizeContext(ctx, pctx); err != nil {
		return unreadable(err)
	}

	fs := newFieldSet()
	info.Encrypted = pctx.Encrypt != nil
	addPDFInfo(fs, pctx)
	info.Signed = addPDFFacts(ctx, fs, pctx, data, info.Encrypted).signed
	if pageXMP > 0 {
		fs.add(GroupDocument, "PDF:PageMetadata", int64(pageXMP), false)
	}
	for _, p := range xmpProps(pctx) {
		addValue(fs, "XMP:"+sanitizeText(p.Name), p.Name, normalize(p.Value), "")
	}
	info.Groups, info.Dropped = fs.result(), fs.dropped

	if hasPDFInfo(pctx) {
		info.Blocks = append(info.Blocks, BlockPDFInfo)
	}
	if _, ok := pctx.RootDict["Metadata"]; ok {
		info.Blocks = append(info.Blocks, BlockXMP)
	}
	if pageXMP > 0 {
		info.Blocks = append(info.Blocks, BlockPageXMP)
	}
	return nil
}

// pageDicts returns the dicts of all pages. It walks the page tree as pdfcpu's
// validation does, by the /Type of each kid: a /Pages node is descended, a /Page
// is a leaf whatever else it holds, and anything else is an error. pdfcpu's
// PageDict trusts the /Count of inner nodes, which validation repairs only at
// the root: a wrong one would skip pages, and Strip and the check of its result
// would skip the same ones. Validation has walked this tree already and capped
// the pages at MaxPDFPages; seen stops a cycle.
func pageDicts(ctx context.Context, pctx *model.Context) ([]types.Dict, error) {
	rootRef, err := pctx.Pages()
	if err != nil {
		return nil, fmt.Errorf("page tree: %w", err)
	}
	root, err := pctx.DereferenceDict(*rootRef)
	if err != nil {
		return nil, fmt.Errorf("page tree: %w", err)
	}
	var pages []types.Dict
	seen := map[int]bool{rootRef.ObjectNumber.Value(): true}
	nodes := []types.Dict{root}
	for len(nodes) > 0 {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("page tree: %w", err)
		}
		node := nodes[len(nodes)-1]
		nodes = nodes[:len(nodes)-1]
		kids, err := pctx.DereferenceArray(node["Kids"])
		if err != nil {
			return nil, fmt.Errorf("page tree: %w", err)
		}
		for _, k := range kids {
			ref, ok := k.(types.IndirectRef)
			if !ok {
				return nil, errors.New("page tree: a kid is not a reference")
			}
			if seen[ref.ObjectNumber.Value()] {
				continue
			}
			seen[ref.ObjectNumber.Value()] = true
			kid, err := pctx.DereferenceDict(ref)
			if err != nil {
				return nil, fmt.Errorf("page tree: %w", err)
			}
			typ, _, err := pctx.DereferenceNameEntry(kid, "Type")
			if err != nil {
				return nil, fmt.Errorf("page tree: %w", err)
			}
			switch {
			case typ != nil && typ.Value() == "Page":
				pages = append(pages, kid)
			case typ != nil && typ.Value() == "Pages":
				nodes = append(nodes, kid)
			default:
				return nil, fmt.Errorf("page tree: object %d is neither a page nor a node", ref.ObjectNumber.Value())
			}
		}
	}
	return pages, nil
}

// addPDFFacts adds what the document is and what it can do, and returns what
// the scan of its objects found.
func addPDFFacts(ctx context.Context, fs *fieldSet, pctx *model.Context, data []byte, encrypted bool) pdfRisks {
	risks := scanPDFObjects(pctx)
	content := ContentText
	if len(pctx.Optimize.Fonts) == 0 {
		content = ContentScan
	}
	fs.add(GroupDocument, "PDF:Pages", int64(pctx.PageCount), false)
	fs.add(GroupDocument, "PDF:PageSize", pageSize(ctx, pctx), false)
	fs.add(GroupDocument, "PDF:Content", content, false)
	if risks.annotations > 0 {
		fs.add(GroupDocument, "PDF:Annotations", int64(risks.annotations), false)
	}
	if pctx.HeaderVersion != nil {
		fs.add(GroupDocument, "PDF:Version", pctx.HeaderVersion.String(), false)
	}
	if n := incrementalUpdates(data, pctx); n > 0 {
		fs.add(GroupDates, "PDF:IncrementalUpdates", n, false)
	}
	fs.add(GroupSecurity, "PDF:Encrypted", encrypted, false)
	fs.add(GroupSecurity, "PDF:JavaScript", risks.javascript, false)
	fs.add(GroupSecurity, "PDF:EmbeddedFiles", risks.embedded, false)
	fs.add(GroupSecurity, "PDF:Signature", risks.signed, false)
	return risks
}

// addPDFInfo adds every entry of the document info dictionary, standard or
// custom.
func addPDFInfo(fs *fieldSet, pctx *model.Context) {
	fs.add(GroupAuthor, "PDF:Author", sanitizeText(pctx.Author), true)
	fs.add(GroupDocument, "PDF:Title", sanitizeText(pctx.Title), false)
	fs.add(GroupDocument, "PDF:Subject", sanitizeText(pctx.Subject), false)
	fs.add(GroupDocument, "PDF:Keywords", sanitizeText(pctx.Keywords), false)
	fs.add(GroupDocument, "PDF:Creator", sanitizeText(pctx.Creator), false)
	fs.add(GroupDocument, "PDF:Producer", sanitizeText(pctx.Producer), false)
	if m, ok := pdfMoment(pctx.XRefTable.CreationDate); ok {
		fs.add(GroupDates, "PDF:CreationDate", m, false)
	}
	if m, ok := pdfMoment(pctx.ModDate); ok {
		fs.add(GroupDates, "PDF:ModDate", m, false)
	}
	for _, name := range slices.Sorted(maps.Keys(pctx.Properties)) {
		value := sanitizeText(pctx.Properties[name])
		fs.add(GroupOther, "PDF:"+sanitizeText(name), value, looksLikeUserPath(value))
	}
}

// hasPDFInfo reports any entry of the document info dictionary, standard or
// custom.
func hasPDFInfo(pctx *model.Context) bool {
	return pctx.Title != "" || pctx.Subject != "" || pctx.Author != "" || pctx.Keywords != "" ||
		pctx.Creator != "" || pctx.Producer != "" || pctx.XRefTable.CreationDate != "" || pctx.ModDate != "" ||
		len(pctx.Properties) > 0
}

// pdfMoment parses a PDF date string ("D:20240102150405+03'00'"); false if absent
// or malformed. The zone is known when the string has one after the seconds.
func pdfMoment(s string) (Moment, bool) {
	if s == "" {
		return Moment{}, false
	}
	t, ok := types.DateTime(s, true)
	if !ok {
		return Moment{}, false
	}
	return Moment{Time: t, HasZone: strings.ContainsAny(strings.TrimPrefix(s, "D:"), "Z+-")}, true
}
