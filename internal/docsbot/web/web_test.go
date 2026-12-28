package web_test

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot/web"
)

const (
	contactEmail = "alexe0110@gmail.com"

	limitedUse = "Most Files's use and transfer to any other app of information received from Google APIs " +
		"will adhere to the Google API Services User Data Policy, including the Limited Use requirements."
	policyURL = `href="https://developers.google.com/terms/api-services-user-data-policy#additional_requirements_for_specific_api_scopes"`
)

var (
	tagRe  = regexp.MustCompile(`<[^>]+>`)
	dateRe = regexp.MustCompile(`\d{2}\.\d{2}\.\d{4}`)
)

// externalMarkers would make a page load something from another origin or run code.
var externalMarkers = []string{"<script", "<link", "<img", "<iframe", "<object", "<embed", " src=", "@import", "url("}

func newMux(t *testing.T) *http.ServeMux {
	t.Helper()
	pages, err := web.New()
	require.NoError(t, err)
	mux := http.NewServeMux()
	pages.RegisterRoutes(mux)
	return mux
}

func do(t *testing.T, mux *http.ServeMux, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req, err := http.NewRequestWithContext(t.Context(), method, path, nil)
	require.NoError(t, err)
	mux.ServeHTTP(rec, req)
	return rec
}

func TestPages_get(t *testing.T) {
	tests := []struct {
		name     string
		path     string
		contains []string
		plain    []string // checked after stripping tags
		excludes []string
	}{
		{
			name: "home",
			path: "/",
			contains: []string{
				"Most Files", `href="/privacy"`, `href="/terms"`, `href="https://t.me/most_files_bot"`,
				"подключите Google Диск или Яндекс Диск", "connect Google Drive or Yandex Disk",
			},
		},
		{
			name:     "privacy",
			path:     "/privacy",
			contains: []string{"Most Files", "drive.file", policyURL},
			plain:    []string{limitedUse},
			excludes: []string{"УТОЧН", "TODO"},
		},
		{
			name: "terms",
			path: "/terms",
			contains: []string{
				"Most Files", `href="/privacy"`, "Republic of Kazakhstan",
				"на ваш Google Диск или Яндекс Диск", "to your Google Drive or Yandex Disk",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, newMux(t), http.MethodGet, tt.path)

			require.Equal(t, http.StatusOK, rec.Code)
			require.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
			require.NotEmpty(t, rec.Header().Get("Cache-Control"))
			require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			require.Contains(t, rec.Header().Get("Content-Security-Policy"), "default-src 'none'")
			require.Equal(t, "28.12.2026", revisionIn(t, rec.Body.String()))

			body := rec.Body.String()
			for _, s := range tt.contains {
				require.Contains(t, body, s)
			}
			plain := html.UnescapeString(tagRe.ReplaceAllString(body, ""))
			for _, s := range tt.plain {
				require.Contains(t, plain, s)
			}
			for _, s := range tt.excludes {
				require.NotContains(t, body, s)
			}
			require.Contains(t, body, `href="mailto:`+contactEmail+`"`)
			require.Contains(t, plain, contactEmail)

			// Language switch: both anchors and both links to them.
			for _, s := range []string{`id="ru"`, `id="en"`, `href="#ru"`, `href="#en"`} {
				require.Contains(t, body, s)
			}
			for _, s := range externalMarkers {
				require.NotContains(t, strings.ToLower(body), s)
			}
		})
	}
}

func TestPrivacy_limitedUseInBothLanguages(t *testing.T) {
	body := do(t, newMux(t), http.MethodGet, "/privacy").Body.String()
	plain := html.UnescapeString(tagRe.ReplaceAllString(body, ""))

	require.Equal(t, 2, strings.Count(plain, limitedUse))
	require.Equal(t, 2, strings.Count(body, policyURL))
}

// The pages name the one thing the bot still makes of files, in both languages.
func TestPages_albumPDFInBothLanguages(t *testing.T) {
	tests := []struct {
		path    string
		phrases []string
	}{
		{"/", []string{"Альбом фото бот может собрать в один PDF.", "combine an album of photos into one PDF."}},
		{"/privacy", []string{
			"при сборке альбома фото в один PDF файлы скачиваются и обрабатываются только в памяти",
			"combining an album of photos into one PDF, files are downloaded and processed in memory only",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			body := do(t, newMux(t), http.MethodGet, tt.path).Body.String()

			for _, s := range tt.phrases {
				require.Contains(t, body, s)
			}
			for _, s := range []string{"/convert", "сжатие", "compression"} {
				require.NotContains(t, body, s)
			}
		})
	}
}

func TestPrivacy_yandexInBothLanguages(t *testing.T) {
	body := do(t, newMux(t), http.MethodGet, "/privacy").Body.String()

	tests := []struct {
		lang    string
		phrases []string
	}{
		{"ru", []string{
			"на серверах Яндекса",
			"Публичные ссылки на файлы мы не создаём",
			"Одновременно можно подключить только одно облако",
			"Документы в отключённом облаке остаются там",
			"файл на Яндекс Диске бот не удаляет — удалите его сами",
			"&rarr; «Облако» &rarr; «Отключить Яндекс Диск»",
		}},
		{"en", []string{
			"on Yandex servers",
			"We do not create public links",
			"Only one cloud can be connected at a time",
			"Documents in a disconnected cloud stay there",
			"the bot does not delete a file on Yandex Disk",
			"&rarr; «Облако» (Cloud) &rarr; «Отключить Яндекс Диск» (Disconnect Yandex Disk)",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			section := sectionByID(t, body, tt.lang)
			for _, s := range append([]string{
				"cloud_api:disk.app_folder",
				"https://id.yandex.ru/personal/data-access",
				"Приложения/Most Files",
			}, tt.phrases...) {
				require.Contains(t, section, s)
			}

			// Google's Limited Use wording is about Google APIs only.
			start := strings.Index(section, `<div class="box">`)
			require.GreaterOrEqual(t, start, 0, "Limited Use box not found")
			box := section[start:]
			end := strings.Index(box, "</div>")
			require.Greater(t, end, 0, "Limited Use box is not closed")
			box = box[:end]
			require.NotContains(t, strings.ToLower(box), "yandex")
			require.NotContains(t, box, "Яндекс")
		})
	}
}

// What is stored, what deleting does and where the buttons are is the same in
// both languages.
func TestPrivacy_dataInBothLanguages(t *testing.T) {
	body := do(t, newMux(t), http.MethodGet, "/privacy").Body.String()

	tests := []struct {
		lang    string
		phrases []string
	}{
		{"ru", []string{
			"срок документа и напоминание о нём",
			"обезличенный ключ аккаунта облака",
			"напоминания о сроках",
			"копию на Google Диске бот по возможности перемещает в корзину",
			"&rarr; «Облако» &rarr; «Отключить Google Диск»",
			"&rarr; «Мои данные» &rarr; «Удалить мои данные»",
			"о завершённых фоновых заданиях — сутки, о неудавшихся — 7 дней",
		}},
		{"en", []string{
			"the document's expiry date and the reminder about it",
			"an opaque key of the cloud account",
			"expiry reminders",
			"a copy on Google Drive is moved to the trash there when possible",
			"&rarr; «Облако» (Cloud) &rarr; «Отключить Google Диск» (Disconnect Google Drive)",
			"&rarr; «Мои данные» (My data) &rarr; «Удалить мои данные» (Delete my data)",
			"finished background jobs are kept for a day, of failed ones for 7 days",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.lang, func(t *testing.T) {
			section := sectionByID(t, body, tt.lang)
			for _, s := range tt.phrases {
				require.Contains(t, section, s)
			}
		})
	}
}

// A fact added to one language only shows as a list item or a heading the other
// lacks.
func TestPages_languagesHaveTheSameShape(t *testing.T) {
	mux := newMux(t)
	for _, path := range []string{"/", "/privacy", "/terms"} {
		body := do(t, mux, http.MethodGet, path).Body.String()
		ru, en := sectionByID(t, body, "ru"), sectionByID(t, body, "en")
		for _, tag := range []string{"<h3>", "<li>"} {
			require.Equal(t, strings.Count(ru, tag), strings.Count(en, tag), "%s %s", path, tag)
		}
	}
}

// sectionByID returns the <section> of one language from the page body.
func sectionByID(t *testing.T, body, id string) string {
	t.Helper()
	start := strings.Index(body, `<section class="lang" id="`+id+`"`)
	require.GreaterOrEqual(t, start, 0)
	end := strings.Index(body[start:], "</section>")
	require.Greater(t, end, 0)
	return body[start : start+end]
}

func TestTemplates_revisionDefinedOnce(t *testing.T) {
	files, err := filepath.Glob("templates/*.html")
	require.NoError(t, err)
	require.NotEmpty(t, files)

	var found []string
	for _, f := range files {
		src, err := os.ReadFile(f)
		require.NoError(t, err)
		found = append(found, dateRe.FindAllString(string(src), -1)...)
	}

	require.Equal(t, []string{"28.12.2026"}, found)
}

func revisionIn(t *testing.T, body string) string {
	t.Helper()
	m := dateRe.FindAllString(body, -1)
	require.NotEmpty(t, m)
	for _, d := range m {
		require.Equal(t, m[0], d, "revision date must be the same everywhere")
	}
	return m[0]
}

func TestPages_head(t *testing.T) {
	// A real server: only it drops the body of a HEAD response.
	srv := httptest.NewServer(newMux(t))
	t.Cleanup(srv.Close)

	for _, path := range []string{"/", "/privacy", "/terms"} {
		t.Run(path, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, srv.URL+path, nil)
			require.NoError(t, err)

			resp, err := srv.Client().Do(req)
			require.NoError(t, err)
			t.Cleanup(func() { _ = resp.Body.Close() })
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			require.Equal(t, http.StatusOK, resp.StatusCode)
			require.Empty(t, body)
			require.Equal(t, "text/html; charset=utf-8", resp.Header.Get("Content-Type"))
		})
	}
}

func TestPages_notServed(t *testing.T) {
	tests := []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/foo", http.StatusNotFound},
		{http.MethodGet, "/privacy/", http.StatusNotFound},
		{http.MethodGet, "/privacy/x", http.StatusNotFound},
		{http.MethodGet, "/terms/", http.StatusNotFound},
		{http.MethodGet, "/index.html", http.StatusNotFound},
		{http.MethodGet, "/Privacy", http.StatusNotFound},
		{http.MethodPost, "/privacy", http.StatusMethodNotAllowed},
		{http.MethodPost, "/", http.StatusMethodNotAllowed},
		{http.MethodPut, "/terms", http.StatusMethodNotAllowed},
		{http.MethodDelete, "/privacy", http.StatusMethodNotAllowed},
	}
	mux := newMux(t)
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			rec := do(t, mux, tt.method, tt.path)

			require.Equal(t, tt.want, rec.Code)
			require.NotContains(t, rec.Body.String(), "Most Files")
		})
	}
}

// The home page is registered at the root; it must not shadow the routes the
// rest of the app mounts, whatever the registration order.
func TestPages_doesNotSwallowOtherRoutes(t *testing.T) {
	pages, err := web.New()
	require.NoError(t, err)

	other := func(mux *http.ServeMux) {
		for _, pattern := range []string{"GET /healthz", "GET /oauth/google/callback", "POST /telegram/webhook"} {
			mux.HandleFunc(pattern, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("other")) })
		}
	}
	orders := map[string]func(*http.ServeMux){
		"pages first": func(m *http.ServeMux) { pages.RegisterRoutes(m); other(m) },
		"pages last":  func(m *http.ServeMux) { other(m); pages.RegisterRoutes(m) },
	}
	tests := []struct {
		method, path, want string
	}{
		{http.MethodGet, "/healthz", "other"},
		{http.MethodGet, "/oauth/google/callback", "other"},
		{http.MethodPost, "/telegram/webhook", "other"},
	}
	for name, register := range orders {
		mux := http.NewServeMux()
		register(mux)
		for _, tt := range tests {
			t.Run(name+" "+tt.path, func(t *testing.T) {
				rec := do(t, mux, tt.method, tt.path)

				require.Equal(t, http.StatusOK, rec.Code)
				require.Equal(t, tt.want, rec.Body.String())
			})
		}
		t.Run(name+" unknown stays 404", func(t *testing.T) {
			require.Equal(t, http.StatusNotFound, do(t, mux, http.MethodGet, "/nope").Code)
		})
	}
}
