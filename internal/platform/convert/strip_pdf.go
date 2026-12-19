package convert

import (
	"bytes"
	"context"
	"errors"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// stripPDF empties the document info dictionary and removes the XMP streams of
// the catalog and of every page. pdfcpu stamps Producer and both dates on every
// write unless the info dictionary is marked as preserved, so an empty
// dictionary is installed first and preserved. XMP of images, forms and other
// objects inside the pages is left as it is: it belongs to the content, which
// the copy keeps unchanged.
func stripPDF(ctx context.Context, data []byte) ([]byte, error) {
	pctx, err := api.ReadAndValidate(ctx, bytes.NewReader(data), pdfConf())
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		return nil, ErrEncrypted
	}
	if err != nil {
		return nil, unreadable(err)
	}
	if pctx.Encrypt != nil {
		return nil, ErrEncrypted
	}
	if pctx.PageCount > MaxPDFPages {
		return nil, ErrPDFTooManyPages
	}

	info, err := pctx.IndRefForNewObject(types.NewDict())
	if err != nil {
		return nil, unreadable(err)
	}
	pctx.Info = info
	pctx.PreserveInfoDict = true
	pctx.RootDict.Delete("Metadata")
	pages, err := pageDicts(ctx, pctx)
	if err != nil {
		return nil, unreadable(err)
	}
	for _, p := range pages {
		p.Delete("Metadata")
	}

	var out outputBuffer
	if err := api.WriteContext(ctx, pctx, &out); err != nil {
		return nil, unreadable(err)
	}
	return out.Bytes(), nil
}
