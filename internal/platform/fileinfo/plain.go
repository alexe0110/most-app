package fileinfo

import (
	"fmt"
	"strings"

	"github.com/alexe0110/most-app/internal/platform/convert"
)

// Plain is the whole list of fields as plain text, for the file that goes with a cut
// screen.
func Plain(title string, info convert.FileInfo) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "%s\n%s · %s · %s\n", titleText(textInfoTitle),
		cleanText(title), typeName(info.Type), HumanSize(int64(info.Size)))
	for _, g := range info.Groups {
		name, _ := groupMeta(g.Group)
		fmt.Fprintf(&sb, "\n%s\n", titleText(name))
		for _, f := range g.Fields {
			s := showField(g.Group, f)
			if s.text == "" {
				continue
			}
			label := s.label
			if label == "" {
				label = s.key
			}
			fmt.Fprintf(&sb, "%s: %s", label, s.text)
			if s.zone != "" {
				fmt.Fprintf(&sb, " (%s)", s.zone)
			}
			sb.WriteString("\n")
			if s.link != "" {
				fmt.Fprintf(&sb, textInfoMapPlain+"\n", s.link)
			}
		}
	}
	if info.Dropped > 0 {
		fmt.Fprintf(&sb, "\n"+textInfoMore+"\n", info.Dropped, plural(info.Dropped, pluralFieldOne, pluralFieldFew, pluralFieldMany))
	}
	return sb.String()
}

// ListName is the name of the text file with the list: "metadata-<base>.txt" for the
// name of the document without its extension.
func ListName(base string) string {
	return fmt.Sprintf(nameMetadataFile, strings.NewReplacer("/", "_", "\\", "_").Replace(base))
}
