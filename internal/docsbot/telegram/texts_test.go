package telegram

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// fileinfoDir is the «О файле» screen, which the bots share.
var fileinfoDir = filepath.Join("..", "..", "platform", "fileinfo")

// userTextFiles hold every text the bot shows (docs/texts.md).
var userTextFiles = []string{"texts.go", filepath.Join("converter", "texts.go"), filepath.Join(fileinfoDir, "texts.go")}

// bannedInTexts are phrases that docs/texts.md rules out; compared in lower case.
var bannedInTexts = []struct{ phrase, why string }{
	{"most docs", "the Drive folder name comes from the config, via %s"},
	{"в google диске", "the preposition is «на Google Диске»"},
	{"выгруз", "the action is «загрузить на Google Диск»"},
	{"jpeg", "the format is written JPG"},
	{"drive", "the product is «Google Диск»"},
}

// constStrings returns the value of every string constant of a Go file, with
// concatenations folded, keyed by the constant's name.
func constStrings(t *testing.T, path string) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
	require.NoError(t, err)
	out := map[string]string{}
	for _, decl := range f.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs := spec.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				if v, ok := foldString(vs.Values[i]); ok {
					out[name.Name] = v
				}
			}
		}
	}
	return out
}

// foldString evaluates a string literal or a concatenation of them.
func foldString(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		v, err := strconv.Unquote(e.Value)
		return v, err == nil
	case *ast.ParenExpr:
		return foldString(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		l, lok := foldString(e.X)
		r, rok := foldString(e.Y)
		return l + r, lok && rok
	}
	return "", false
}

func TestTexts_followTheGlossary(t *testing.T) {
	for _, file := range userTextFiles {
		consts := constStrings(t, file)
		require.Greater(t, len(consts), 15, "%s: the constants are read, concatenations included", file)
		for name, text := range consts {
			lower := strings.ToLower(text)
			for _, b := range bannedInTexts {
				require.NotContains(t, lower, b.phrase, "%s in %s: %s", name, file, b.why)
			}
		}
	}
}

func TestTexts_noDoubleSpacesOrStrayFormatVerbs(t *testing.T) {
	for _, file := range userTextFiles {
		for name, text := range constStrings(t, file) {
			require.NotContains(t, text, "  ", "%s in %s: double space", name, file)
			require.NotContains(t, text, "%!", "%s in %s", name, file)
			require.NotContains(t, text, "%v", "%s in %s: use a typed verb", name, file)
			require.False(t, numberThenPlainSpace.MatchString(text), "%s in %s: a non-breaking space goes between a number and its unit", name, file)
		}
	}
}

// numberThenPlainSpace finds a number (or its %d) split from the unit by a plain
// space, which lets the unit wrap to the next line alone.
var numberThenPlainSpace = regexp.MustCompile(`(\d|%d) (МБ|КБ|стр\.)`)

// A user-facing string spelled out in code instead of texts.go skips the
// glossary check above, so the phrases are looked for in every literal of the
// adapter, the converter and the shared screen, not only in the text files.
func TestTexts_noBannedPhraseInAnyLiteral(t *testing.T) {
	for _, dir := range []string{".", "converter", fileinfoDir} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		for _, path := range files {
			if strings.HasSuffix(path, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.SkipObjectResolution)
			require.NoError(t, err)
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				v, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				// Not "jpeg" or "drive": MIME types and URLs are not user texts.
				for _, b := range bannedInTexts[:3] {
					require.NotContains(t, strings.ToLower(v), b.phrase, "%s: %s", path, b.why)
				}
				return true
			})
		}
	}
}

// The Drive folder name is configuration. Outside the default's one declaration
// in platform/gdrive no code string may spell it out, or a renamed folder would
// still be shown under the old name.
func TestTexts_folderNameIsNotHardcoded(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	allowed := filepath.Join(root, "internal", "platform", "gdrive")
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); name != "." && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || filepath.Dir(path) == allowed {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution) // comments are not parsed into the tree
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				require.NotContains(t, lit.Value, "Most Docs", path)
			}
			return true
		})
		return nil
	})
	require.NoError(t, err)
}

// Every button label fits its row (docs/texts.md): one button per row up to 25
// characters, two per row up to 16. A label naming a cloud is checked with every
// cloud's name.
func TestTexts_buttonsFitTheirRow(t *testing.T) {
	// The case a cloud-naming label takes, and its row limit.
	named := map[string]struct {
		phrase func(cloudName) string
		limit  int
	}{
		"btnOpenFolder":   {func(c cloudName) string { return c.Loc }, 25},
		"btnDisconnect":   {func(c cloudName) string { return c.Nom }, 25},
		"btnConnectCloud": {func(c cloudName) string { return c.Nom }, 25}, // one cloud per row
	}
	clouds := []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex, ""}
	for name, text := range constStrings(t, "texts.go") {
		if !strings.HasPrefix(name, "btn") {
			continue
		}
		if !strings.Contains(text, "%s") {
			require.LessOrEqual(t, utf8.RuneCountInString(text), 25, "%s: %q", name, text)
			continue
		}
		n, ok := named[name]
		require.True(t, ok, "%s names something: add its case and row limit here", name)
		for _, p := range clouds {
			label := fmt.Sprintf(text, n.phrase(cloudOf(p)))
			require.LessOrEqual(t, utf8.RuneCountInString(label), n.limit, "%s: %q", name, label)
		}
	}
}

// Every text that names a cloud reads right with each cloud's phrase: the
// preposition and the case fit the sentence, also for the plain «облако».
func TestTexts_cloudPhrasesReadRight(t *testing.T) {
	loc := func(c cloudName) string { return c.Loc }
	locTitle := func(c cloudName) string { return c.LocTitle }
	acc := func(c cloudName) string { return c.Acc }
	dat := func(c cloudName) string { return c.Dat }
	nom := func(c cloudName) string { return c.Nom }
	gen := func(c cloudName) string { return c.Gen }
	title := func(c cloudName) string { return c.Title }
	account := func(c cloudName) string { return c.Account }
	tests := []struct {
		name     string
		template string
		phrase   func(cloudName) string
		want     [3]string // google, yandex, no cloud
	}{
		{"storage pending", textStoragePending, acc, [3]string{"Загружаю на Google Диск…", "Загружаю на Яндекс Диск…", "Загружаю в облако…"}},
		{"storage syncing", textStorageSyncing, loc, [3]string{"Обновляю на Google Диске…", "Обновляю на Яндекс Диске…", "Обновляю в облаке…"}},
		{"storage in cloud", textStorageInDrive, title, [3]string{"Telegram · Google Диск", "Telegram · Яндекс Диск", "Telegram · Облако"}},
		{"storage failed", textStorageFailed, acc, [3]string{"Не удалось загрузить на Google Диск.", "Не удалось загрузить на Яндекс Диск.", "Не удалось загрузить в облако."}},
		{"storage sync failed", textStorageSyncFailed, loc, [3]string{"обновить файл на Google Диске.", "обновить файл на Яндекс Диске.", "обновить файл в облаке."}},
		{"storage access lost", textStorageSyncRevoked, dat, [3]string{"Нет доступа к Google Диску.", "Нет доступа к Яндекс Диску.", "Нет доступа к облаку."}},
		{"storage account not verified", textStorageUnverified, loc, [3]string{"аккаунт копии на Google Диске.", "аккаунт копии на Яндекс Диске.", "аккаунт копии в облаке."}},
		{"storage upload unclear", textStorageUploadUnclear, acc, [3]string{"Результат загрузки на Google Диск неизвестен:", "Результат загрузки на Яндекс Диск неизвестен:", "Результат загрузки в облако неизвестен:"}},
		{"storage upload unknown", textStorageUploadUnknown, loc, [3]string{"Проверь папку на Google Диске.", "Проверь папку на Яндекс Диске.", "Проверь папку в облаке."}},
		{"storage sync unknown", textStorageSyncUnknown, loc, [3]string{"изменение файла на Google Диске.", "изменение файла на Яндекс Диске.", "изменение файла в облаке."}},
		{"storage sync manual", textStorageSyncManual, loc, [3]string{"Файл на Google Диске не менял.", "Файл на Яндекс Диске не менял.", "Файл в облаке не менял."}},
		{"change does not reach the copy", textSeparateCopyKept, loc, [3]string{"Копия на Google Диске осталась", "Копия на Яндекс Диске осталась", "Копия в облаке осталась"}},
		{"change stays in Telegram", textManualCopyEdit, loc, [3]string{"Если копия есть на Google Диске, измени", "Если копия есть на Яндекс Диске, измени", "Если копия есть в облаке, измени"}},
		{"storage missing", textStorageMissing, loc, [3]string{"Файла нет на Google Диске. Документ", "Файла нет на Яндекс Диске. Документ", "Файла нет в облаке. Документ"}},
		{"file stayed", textDriveFileStayed, loc, [3]string{"Файл остался на Google Диске в прежней папке — перенеси его вручную, если нужно.", "Файл остался на Яндекс Диске в прежней папке — перенеси его вручную, если нужно.", "Файл остался в облаке в прежней папке — перенеси его вручную, если нужно."}},
		{"delete to trash", textDeleteTrash, gen, [3]string{"в корзину Google Диска.", "в корзину Яндекс Диска.", "в корзину облака."}},
		{"delete to trash, account not verified", textDeleteTrashUnverified, gen, [3]string{"в корзину Google Диска.", "в корзину Яндекс Диска.", "в корзину облака."}},
		{"delete, another account", textDeleteOtherAccount, loc, [3]string{"Файл на Google Диске останется:", "Файл на Яндекс Диске останется:", "Файл в облаке останется:"}},
		{"delete, not connected", textDeleteNotConnected, loc, [3]string{"Файл на Google Диске останется:", "Файл на Яндекс Диске останется:", "Файл в облаке останется:"}},
		{"delete, file not touched", textDeleteUnchanged, loc, [3]string{"Файл на Google Диске я не меняю.", "Файл на Яндекс Диске я не меняю.", "Файл в облаке я не меняю."}},
		{"delete, outcome unknown", textDeleteUnknown, loc, [3]string{"операция с файлом на Google Диске не", "операция с файлом на Яндекс Диске не", "операция с файлом в облаке не"}},
		{"delete, connection not read", textDeleteUnchecked, dat, [3]string{"подключение к Google Диску,", "подключение к Яндекс Диску,", "подключение к облаку,"}},
		{"delete kept", textDeletedRemoteKept, loc, [3]string{"Документ удалён. Файл остался на Google Диске — удали его вручную.", "Документ удалён. Файл остался на Яндекс Диске — удали его вручную.", "Документ удалён. Файл остался в облаке — удали его вручную."}},
		{"status running", textStatusRunning, acc, [3]string{"Загружаю на Google Диск<", "Загружаю на Яндекс Диск<", "Загружаю в облако<"}},
		{"status partial", textStatusPartial, locTitle, [3]string{">На Google Диске — 2 из", ">На Яндекс Диске — 2 из", ">В облаке — 2 из"}},
		{"copy", textCopyTitle, loc, [3]string{">Копия на Google Диске<", ">Копия на Яндекс Диске<", ">Копия в облаке<"}},
		{"copy, outcome unknown", textCopyTitleUnknown, loc, [3]string{">Где искать копию на Google Диске<", ">Где искать копию на Яндекс Диске<", ">Где искать копию в облаке<"}},
		{"copy kept", textCopyKept, loc, [3]string{"файл на Google Диске останется", "файл на Яндекс Диске останется", "файл в облаке останется"}},
		{"trouble missing", textTroubleMissing, loc, [3]string{"Файла нет на Google Диске:", "Файла нет на Яндекс Диске:", "Файла нет в облаке:"}},
		{"quota reason", textReasonQuota, locTitle, [3]string{"На Google Диске нет места.", "На Яндекс Диске нет места.", "В облаке нет места."}},
		{"access lost reason", textReasonRevoked, dat, [3]string{"потерял доступ к Google Диску. Подключи его", "потерял доступ к Яндекс Диску. Подключи его", "потерял доступ к облаку. Подключи его"}},
		{"unclear outcome reason", textReasonUnclear, loc, [3]string{"поищу файл на Google Диске.", "поищу файл на Яндекс Диске.", "поищу файл в облаке."}},
		{"unknown outcome reason", textReasonUnknown, loc, [3]string{"Проверь папку на Google Диске.", "Проверь папку на Яндекс Диске.", "Проверь папку в облаке."}},
		{"disconnected", textDisconnected, nom, [3]string{"Отключил Google Диск.", "Отключил Яндекс Диск.", "Отключил облако."}},
		{"disconnect confirm", textDisconnectConfirm, nom, [3]string{"Отключить Google Диск?", "Отключить Яндекс Диск?", "Отключить облако?"}},
		{"other account", textStorageOtherAccount, nom, [3]string{"Не подключил Google Диск:", "Не подключил Яндекс Диск:", "Не подключил облако:"}},
		{"other account disconnect", textStorageOtherAccount, nom, [3]string{"сначала отключи Google Диск —", "сначала отключи Яндекс Диск —", "сначала отключи облако —"}},
		{"transfer offer", textTransferOffer, acc, [3]string{"Загрузить на Google Диск 2 документа из Telegram?", "Загрузить на Яндекс Диск 2 документа из Telegram?", "Загрузить в облако 2 документа из Telegram?"}},
		{"reconnect", textReconnect, dat, [3]string{"потерял доступ к Google Диску", "потерял доступ к Яндекс Диску", "потерял доступ к облаку"}},
		{"cloud without access", textCloudNoAccess, dat, [3]string{"Нет доступа к Google Диску<", "Нет доступа к Яндекс Диску<", "Нет доступа к облаку<"}},
		{"cloud account unknown", textCloudAccountUnknown, gen, [3]string{"проверить аккаунт Google Диска<", "проверить аккаунт Яндекс Диска<", "проверить аккаунт облака<"}},
		{"cloud regain", textCloudRegain, account, [3]string{"подключи тот же аккаунт Google.", "подключи тот же аккаунт Яндекса.", "подключи тот же аккаунт облака."}},
		{"cloud switch", textCloudSwitch, loc, [3]string{"Файлы на Google Диске останутся.", "Файлы на Яндекс Диске останутся.", "Файлы в облаке останутся."}},
		{"settings copies", textSettingsCopies, locTitle, [3]string{"• На Google Диске — 2", "• На Яндекс Диске — 2", "• В облаке — 2"}},
		{"settings in other account", textSettingsOtherAccount, locTitle, [3]string{"• На Google Диске, в другом аккаунте — 2", "• На Яндекс Диске, в другом аккаунте — 2", "• В облаке, в другом аккаунте — 2"}},
		{"storage in other account", textStorageInOtherAcc, loc, [3]string{"Копия на Google Диске в другом аккаунте,", "Копия на Яндекс Диске в другом аккаунте,", "Копия в облаке в другом аккаунте,"}},
		{"check none", textCheckNone, loc, [3]string{"Копий на Google Диске для проверки нет.", "Копий на Яндекс Диске для проверки нет.", "Копий в облаке для проверки нет."}},
		{"check unavailable", textCheckUnavailable, title, [3]string{"Google Диск не отвечает.", "Яндекс Диск не отвечает.", "Облако не отвечает."}},
		{"check revoked", textCheckRevoked, dat, [3]string{"потерял доступ к Google Диску.", "потерял доступ к Яндекс Диску.", "потерял доступ к облаку."}},
		{"delete kept in other account", textDeletedOtherAccount, loc, [3]string{"Документ удалён. Файл остался на Google Диске в другом аккаунте — удали его вручную.", "Документ удалён. Файл остался на Яндекс Диске в другом аккаунте — удали его вручную.", "Документ удалён. Файл остался в облаке в другом аккаунте — удали его вручную."}},
	}
	clouds := []docsbot.Provider{docsbot.ProviderGoogle, docsbot.ProviderYandex, ""}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for i, p := range clouds {
				got := strings.Replace(tt.template, "%s", tt.phrase(cloudOf(p)), 1)
				if strings.Contains(tt.template, "%d") {
					got = strings.Replace(got, "%d", "2", 1)
					got = strings.Replace(got, "%s", "документа", 1)
				}
				if strings.Count(tt.template, "%s") > 1 {
					got = strings.ReplaceAll(got, "%s", tt.phrase(cloudOf(p)))
				}
				require.Contains(t, got, tt.want[i], tt.template)
			}
		})
	}
}
