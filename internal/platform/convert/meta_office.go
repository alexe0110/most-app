package convert

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"time"
)

// Office package parts that hold the document properties.
const (
	officeCorePart   = "docProps/core.xml"
	officeAppPart    = "docProps/app.xml"
	officeCustomPart = "docProps/custom.xml"
)

// maxOfficePartBytes bounds one properties part read from a package: the zip's
// declared sizes are the stranger's word, so a bomb can't be left to Read.
const maxOfficePartBytes = 1 << 20

// propsPart is a properties part as the list of its child elements, every
// one of them: a property the screen has no label for (dc:language,
// cp:contentStatus, TotalTime, …) is metadata all the same, and Strip
// empties the whole part. Elements match by local name.
type propsPart struct {
	Props []struct {
		XMLName xml.Name
		Value   string `xml:",chardata"`
	} `xml:",any"`
}

// value is the text of the first property with the local name, "" if none.
func (p *propsPart) value(name string) string {
	for _, e := range p.Props {
		if e.XMLName.Local == name {
			return e.Value
		}
	}
	return ""
}

// count is how many properties have the local name.
func (p *propsPart) count(name string) int {
	n := 0
	for _, e := range p.Props {
		if e.XMLName.Local == name {
			n++
		}
	}
	return n
}

// inspectOffice reads docProps of a DOCX, XLSX or PPTX.
func inspectOffice(data []byte, info *FileInfo) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return unreadable(err)
	}
	var core, app, custom propsPart
	for _, f := range zr.File {
		var dst *propsPart
		switch f.Name {
		case officeCorePart:
			dst = &core
		case officeAppPart:
			dst = &app
		case officeCustomPart:
			dst = &custom
		default:
			continue
		}
		if err := decodePart(f, dst); err != nil {
			return unreadable(err)
		}
	}

	fs := newFieldSet()
	fs.add(GroupAuthor, "Office:Creator", sanitizeText(core.value("creator")), true)
	fs.add(GroupAuthor, "Office:LastModifiedBy", sanitizeText(core.value("lastModifiedBy")), true)
	fs.add(GroupAuthor, "Office:Company", sanitizeText(app.value("Company")), true)
	fs.add(GroupAuthor, "Office:Manager", sanitizeText(app.value("Manager")), true)
	addOfficeMoment(fs, "Office:Created", core.value("created"))
	addOfficeMoment(fs, "Office:Modified", core.value("modified"))
	addOfficeMoment(fs, "Office:LastPrinted", core.value("lastPrinted"))
	fs.add(GroupDocument, "Office:Title", sanitizeText(core.value("title")), false)
	fs.add(GroupDocument, "Office:Subject", sanitizeText(core.value("subject")), false)
	fs.add(GroupDocument, "Office:Keywords", sanitizeText(core.value("keywords")), false)
	fs.add(GroupDocument, "Office:Description", sanitizeText(core.value("description")), false)
	fs.add(GroupDocument, "Office:Category", sanitizeText(core.value("category")), false)
	fs.add(GroupDocument, "Office:Revision", sanitizeText(core.value("revision")), false)
	fs.add(GroupDevice, "Office:Application", sanitizeText(app.value("Application")), false)
	fs.add(GroupDevice, "Office:AppVersion", sanitizeText(app.value("AppVersion")), false)
	template := app.value("Template")
	fs.add(GroupDocument, "Office:Template", sanitizeText(template), looksLikeUserPath(template))
	if n := custom.count("property"); n > 0 {
		fs.add(GroupOther, "Office:CustomProperties", int64(n), false)
	}
	info.Groups, info.Dropped = fs.result(), fs.dropped

	if len(core.Props)+len(app.Props)+len(custom.Props) > 0 {
		info.Blocks = append(info.Blocks, BlockOfficeProps)
	}
	return nil
}

// decodePart parses one XML part, reading at most maxOfficePartBytes.
func decodePart(f *zip.File, dst *propsPart) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer func() { _ = rc.Close() }() // read-only: a close error loses nothing

	dec := xml.NewDecoder(io.LimitReader(rc, maxOfficePartBytes))
	return dec.Decode(dst)
}

// officeTime parses a W3CDTF value; zero if absent or malformed.
func officeTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
	if err != nil {
		return time.Time{}
	}
	return t
}

// addOfficeMoment adds a W3CDTF date; a malformed one is left out.
func addOfficeMoment(fs *fieldSet, key, s string) {
	if t := officeTime(s); !t.IsZero() {
		fs.add(GroupDates, key, Moment{Time: t, HasZone: true}, false)
	}
}
