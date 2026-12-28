package yadisk

import (
	"cmp"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"sort"
	"strconv"
	"sync"
	"testing"
)

const testToken = "tok-SECRET"

// fakeTokens hands out testToken, and renewed for a rejected one unless it is empty.
type fakeTokens struct {
	err, renewErr error
	renewed       string
	rejected      *[]string // the tokens asked to be replaced
}

func (f fakeTokens) AccessToken(context.Context, string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return testToken, nil
}

func (f fakeTokens) RenewAccessToken(_ context.Context, _, rejected string) (string, error) {
	if f.rejected != nil {
		*f.rejected = append(*f.rejected, rejected)
	}
	return cmp.Or(f.renewed, testToken), f.renewErr
}

type fakeFile struct {
	data  []byte
	props map[string]any
	kind  string
}

// fakeDisk is an in-memory Yandex Disk REST API. Overwrites drop
// custom_properties: the worst case the client must survive.
type fakeDisk struct {
	mu      sync.Mutex
	url     string
	folders map[string]bool
	files   map[string]*fakeFile
	pending map[string]*fakeFile // accepted with 202, not on the disk yet

	put202  bool           // PUT to the upload href answers 202 and parks the file
	keepOld bool           // with put202, an overwritten file stays visible until the new one lands
	putData []byte         // if set, PUT stores these bytes instead of the body (a damaged upload)
	refuse  string         // the token answered with 401
	fail    map[string]int // "METHOD /url/path" -> forced status
	once    map[string]int // like fail, for the first call only
	calls   []fakeCall
}

type fakeCall struct {
	method, urlPath, diskPath, auth string
	query                           map[string][]string
}

func newFakeDisk(t *testing.T) *fakeDisk {
	t.Helper()
	d := &fakeDisk{folders: map[string]bool{}, files: map[string]*fakeFile{}, pending: map[string]*fakeFile{},
		fail: map[string]int{}, once: map[string]int{}}
	srv := httptest.NewServer(d)
	t.Cleanup(srv.Close)
	d.url = srv.URL
	return d
}

func (d *fakeDisk) svc() *Service {
	return New(fakeTokens{}, WithBaseURL(d.url))
}

func (d *fakeDisk) addFile(p string, data []byte, docID string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.folders[path.Dir(p)+"/"] = true
	f := &fakeFile{data: data, props: map[string]any{}, kind: "file"}
	if docID != "" {
		f.props[docIDProperty] = docID
	}
	d.files[p] = f
}

// land moves files accepted with 202 onto the disk; later PUTs store at once.
func (d *fakeDisk) land() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for p, f := range d.pending {
		d.files[p] = f
	}
	clear(d.pending)
	d.put202 = false
}

func (d *fakeDisk) file(p string) *fakeFile {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.files[p]
}

// count returns how many calls hit "METHOD /url/path".
func (d *fakeDisk) count(key string) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := 0
	for _, c := range d.calls {
		if c.method+" "+c.urlPath == key {
			n++
		}
	}
	return n
}

func (d *fakeDisk) callsTo(key string) []fakeCall {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []fakeCall
	for _, c := range d.calls {
		if c.method+" "+c.urlPath == key {
			out = append(out, c)
		}
	}
	return out
}

func (d *fakeDisk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	q := r.URL.Query()
	p := q.Get("path")
	key := r.Method + " " + r.URL.Path
	d.calls = append(d.calls, fakeCall{r.Method, r.URL.Path, p, r.Header.Get("Authorization"), q})
	if d.refuse != "" && r.Header.Get("Authorization") == "OAuth "+d.refuse {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	st := d.fail[key]
	if o := d.once[key]; o != 0 {
		st = o
		delete(d.once, key)
	}
	if st != 0 {
		w.WriteHeader(st)
		_, _ = io.WriteString(w, `{"message":"SECRETBODY scan.pdf"}`)
		return
	}
	switch key {
	case "PUT /v1/disk/resources":
		if d.folders[p+"/"] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		d.folders[p+"/"] = true
		w.WriteHeader(http.StatusCreated)
	case "GET /v1/disk/resources":
		d.get(w, p, q)
	case "PATCH /v1/disk/resources":
		f, ok := d.files[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body struct {
			Props map[string]any `json:"custom_properties"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		for k, v := range body.Props {
			f.props[k] = v
		}
		writeResource(w, path.Base(p), f)
	case "DELETE /v1/disk/resources":
		if _, ok := d.files[p]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(d.files, p)
		w.WriteHeader(http.StatusNoContent)
	case "GET /v1/disk/resources/upload":
		d.link(w, p, q.Get("overwrite") == "true")
	case "PUT /href":
		data, _ := io.ReadAll(r.Body)
		if d.putData != nil {
			data = d.putData
		}
		f := &fakeFile{data: data, props: map[string]any{}, kind: "file"}
		if d.files[p] != nil && q.Get("overwrite") != "true" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if d.put202 {
			// Worst case for an overwrite: the old file is gone before the new one lands.
			if !d.keepOld {
				delete(d.files, p)
			}
			d.pending[p] = f
			w.WriteHeader(http.StatusAccepted)
			return
		}
		d.files[p] = f
		w.WriteHeader(http.StatusCreated)
	case "POST /v1/disk/resources/move":
		d.move(w, q.Get("from"), p)
	default:
		w.WriteHeader(http.StatusBadRequest)
	}
}

func (d *fakeDisk) get(w http.ResponseWriter, p string, q map[string][]string) {
	if f, ok := d.files[p]; ok {
		writeResource(w, path.Base(p), f)
		return
	}
	if !d.folders[p+"/"] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var names []string
	for fp := range d.files {
		if path.Dir(fp) == p {
			names = append(names, fp)
		}
	}
	sort.Strings(names)
	limit, _ := strconv.Atoi(first(q["limit"]))
	offset, _ := strconv.Atoi(first(q["offset"]))
	items := []map[string]any{}
	for i := offset; i < len(names) && i < offset+limit; i++ {
		items = append(items, resourceJSON(path.Base(names[i]), d.files[names[i]]))
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"type": "dir", "_embedded": map[string]any{"items": items, "total": len(names)}})
}

func (d *fakeDisk) link(w http.ResponseWriter, p string, overwrite bool) {
	if !d.folders[path.Dir(p)+"/"] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if !overwrite && (d.files[p] != nil || d.pending[p] != nil) {
		w.WriteHeader(http.StatusConflict)
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{"href": d.url + "/href?path=" + url.QueryEscape(p) + "&overwrite=" + strconv.FormatBool(overwrite), "method": "PUT"})
}

func (d *fakeDisk) move(w http.ResponseWriter, from, to string) {
	f, ok := d.files[from]
	switch {
	case !ok, !d.folders[path.Dir(to)+"/"]:
		w.WriteHeader(http.StatusNotFound)
	case d.files[to] != nil:
		w.WriteHeader(http.StatusConflict)
	default:
		delete(d.files, from)
		d.files[to] = f
		w.WriteHeader(http.StatusCreated)
	}
}

func md5hex(b []byte) string {
	sum := md5.Sum(b)
	return hex.EncodeToString(sum[:])
}

func resourceJSON(name string, f *fakeFile) map[string]any {
	return map[string]any{"name": name, "path": "disk:/Приложения/Most/" + name, "md5": md5hex(f.data),
		"size": len(f.data), "custom_properties": f.props, "type": f.kind}
}

func writeResource(w http.ResponseWriter, name string, f *fakeFile) {
	_ = json.NewEncoder(w).Encode(resourceJSON(name, f))
}

func first(v []string) string {
	if len(v) == 0 {
		return ""
	}
	return v[0]
}
