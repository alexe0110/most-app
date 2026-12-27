package main

import (
	"crypto/md5" //nolint:gosec // the Disk reports md5 of the content; it is not a secret
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/alexe0110/most-app/internal/docsbot"
	"github.com/alexe0110/most-app/internal/docsbot/docsbottest"
	"github.com/alexe0110/most-app/internal/platform/yadisk"
)

// memoryDisk is the part of Yandex Disk the bot uses to make a copy. It fails on
// anything else, a deletion or a move above all.
type memoryDisk struct {
	t       *testing.T
	folders map[string]bool
	files   map[string]string // path -> content
	linked  []string          // paths asked an upload link for, without repeats
}

func newMemoryDisk(t *testing.T) *memoryDisk {
	return &memoryDisk{t: t, folders: map[string]bool{}, files: map[string]string{}}
}

func diskResource(p, content string) map[string]any {
	sum := md5.Sum([]byte(content)) //nolint:gosec // see import
	return map[string]any{"name": path.Base(p), "type": "file", "md5": hex.EncodeToString(sum[:]), "size": len(content)}
}

func (d *memoryDisk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := q.Get("path")
	content, exists := d.files[p]
	var answer any
	switch r.Method + " " + r.URL.Path {
	case "PUT /v1/disk/resources":
		if d.folders[p] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		d.folders[p] = true
		w.WriteHeader(http.StatusCreated)
		return
	case "GET /v1/disk/resources":
		switch {
		case exists:
			answer = diskResource(p, content)
		case d.folders[p]:
			items := []any{}
			for file, content := range d.files {
				if path.Dir(file) == p {
					items = append(items, diskResource(file, content))
				}
			}
			answer = map[string]any{"type": "dir", "_embedded": map[string]any{"items": items}}
		default:
			w.WriteHeader(http.StatusNotFound)
			return
		}
	case "GET /v1/disk/resources/upload":
		require.Equal(d.t, "false", q.Get("overwrite"))
		if exists {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if n := len(d.linked); n == 0 || d.linked[n-1] != p {
			d.linked = append(d.linked, p)
		}
		answer = map[string]string{"href": "https://disk.example/put?" + r.URL.RawQuery}
	case "PUT /put":
		if exists {
			w.WriteHeader(http.StatusConflict)
			return
		}
		body, err := io.ReadAll(r.Body)
		require.NoError(d.t, err)
		d.files[p] = string(body)
		w.WriteHeader(http.StatusCreated)
		return
	default:
		d.t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	_ = json.NewEncoder(w).Encode(answer)
}

func newDiskEnv(disk *memoryDisk, tr *spoiledCloud) faultEnv {
	tr.cloud = disk
	yd := yadisk.New(staticTokens{}, yadisk.WithHTTPClient(&http.Client{Transport: tr}))
	return newFaultEnv(docsbot.ProviderYandex, yadiskStorage{yd: yd}, nil)
}

func isDiskPut(r *http.Request) bool { return r.URL.Path == "/put" }

// diskEnd is how an upload to Yandex Disk ends.
type diskEnd struct {
	reason docsbot.BackupReason
	files  int
	path   bool // the document remembers where its copy is or may be
}

// Whatever Disk answers to the file, and whether or not it stored it, there is
// at most one copy, and a document that is not sure of it says so.
func TestYandexDisk_putFaultsLeaveOneCopy(t *testing.T) {
	copied := diskEnd{docsbot.BackupReasonIndependent, 1, true}
	unknown := diskEnd{docsbot.BackupReasonManual, 0, true}
	absent := diskEnd{docsbot.BackupReasonUnavailable, 0, false}
	status := func(code int) answerFault { return answerFault{name: fmt.Sprint(code), status: code} }
	tests := []struct {
		fault answerFault
		once  diskEnd // the fault passes after the first answer
		lost  diskEnd // the fault stays and the file is never stored
	}{
		{status(http.StatusAccepted), copied, unknown},
		{status(http.StatusInternalServerError), copied, unknown},
		{fault503, copied, unknown},
		{faultTimeout, copied, unknown},
		{faultBroken, copied, unknown},
		{status(http.StatusBadRequest), copied, absent},
		{status(http.StatusConflict), copied, absent},
		{status(http.StatusRequestEntityTooLarge), copied, absent},
		{fault429, copied, absent},
		{status(http.StatusLocked), copied, absent},
		{status(http.StatusInsufficientStorage), diskEnd{reason: docsbot.BackupReasonQuota}, diskEnd{reason: docsbot.BackupReasonQuota}},
	}
	for _, tt := range tests {
		full := tt.fault.status == http.StatusInsufficientStorage
		for _, landed := range []bool{false, true} {
			if landed && (tt.fault.refuses() || full) {
				continue
			}
			for _, times := range []int{1, always} {
				want := tt.once
				if times == always && !landed {
					want = tt.lost
				}
				t.Run(fmt.Sprintf("%s/landed=%t/times=%d", tt.fault.name, landed, times), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						disk := newMemoryDisk(t)
						tr := &spoiledCloud{match: isDiskPut, fault: tt.fault, landed: landed, times: times}
						e := newDiskEnv(disk, tr)

						e.upload(t)

						doc := e.doc()
						require.Equal(t, docsbot.BackupFailed, doc.BackupStatus)
						require.Equal(t, want, diskEnd{doc.BackupReason, len(disk.files), doc.RemoteID != ""})
						require.Equal(t, []string{"app:/" + docsbot.CatPassport.FolderName() + "/scan.pdf"}, disk.linked, "one path for all attempts")
						err := e.svc.RetryBackup(t.Context(), doc.UserID, doc.ID, docsbot.CardMessage{})
						require.Equal(t, want.path, err != nil, "repeated by the user only while there can be no copy")
					})
				})
			}
		}
	}
}

// Failures before the file is sent leave nothing to look at.
func TestYandexDisk_failuresBeforeSendingAreRetryable(t *testing.T) {
	steps := map[string]func(*http.Request) bool{
		"list":   func(r *http.Request) bool { return r.Method == http.MethodGet && r.URL.Path == "/v1/disk/resources" },
		"folder": func(r *http.Request) bool { return r.Method == http.MethodPut && r.URL.Path == "/v1/disk/resources" },
		"link":   func(r *http.Request) bool { return strings.HasSuffix(r.URL.Path, "/upload") },
	}
	locked := answerFault{name: "423", status: http.StatusLocked}
	badRequest := answerFault{name: "400", status: http.StatusBadRequest}
	for step, match := range steps {
		for _, fault := range []answerFault{fault429, locked, badRequest, fault503, faultTimeout, faultBroken} {
			for _, times := range []int{1, always} {
				t.Run(fmt.Sprintf("%s/%s/times=%d", step, fault.name, times), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						disk := newMemoryDisk(t)
						e := newDiskEnv(disk, &spoiledCloud{match: match, fault: fault, times: times})

						e.upload(t)

						want := docsbot.BackupReasonIndependent
						if times == always {
							want = docsbot.BackupReasonUnavailable
							require.Empty(t, disk.files)
							require.Empty(t, e.doc().RemoteID)
						}
						require.Equal(t, want, e.doc().BackupReason)
					})
				})
			}
		}
	}
}

// Between two attempts the path or the connection may stop being the bot's.
func TestYandexDisk_changesBetweenAttempts(t *testing.T) {
	reserved := "app:/" + docsbot.CatPassport.FolderName() + "/scan.pdf"
	tests := []struct {
		name   string
		change func(*memoryDisk, faultEnv)
		reason docsbot.BackupReason
		files  map[string]string
	}{
		{"another file takes the path", func(d *memoryDisk, _ faultEnv) { d.files[reserved] = "the user's" },
			docsbot.BackupReasonManual, map[string]string{reserved: "the user's"}},
		{"the document is renamed and moved", func(_ *memoryDisk, e faultEnv) {
			doc := e.doc()
			doc.Title, doc.Category, doc.MetaVersion = "renamed", docsbot.CatWork, 2
			e.repo.Docs[e.id] = doc
		}, docsbot.BackupReasonIndependent, map[string]string{reserved: fileBytes}},
		{"the folder is gone", func(d *memoryDisk, _ faultEnv) { clear(d.folders) },
			docsbot.BackupReasonIndependent, map[string]string{reserved: fileBytes}},
		{"another account is connected", func(_ *memoryDisk, e faultEnv) { e.repo.Account = "account-b" },
			docsbot.BackupReasonManual, map[string]string{}},
		{"the cloud is disconnected", func(_ *memoryDisk, e faultEnv) { e.repo.Chosen = "" },
			docsbot.BackupReasonManual, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				disk := newMemoryDisk(t)
				e := newDiskEnv(disk, &spoiledCloud{match: isDiskPut, fault: faultBroken, times: 1})
				_, err := e.svc.Backup(t.Context(), docsbottest.TestUserID, e.id)
				require.Error(t, err)
				tt.change(disk, e)

				e.upload(t)

				require.Equal(t, tt.reason, e.doc().BackupReason)
				require.Equal(t, reserved, e.doc().RemoteID)
				require.Equal(t, tt.files, disk.files)
			})
		})
	}
}

// A document deleted between two attempts gets no further request.
func TestYandexDisk_deletedBetweenAttempts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		disk := newMemoryDisk(t)
		tr := &spoiledCloud{match: isDiskPut, fault: faultBroken, times: 1}
		e := newDiskEnv(disk, tr)
		_, err := e.svc.Backup(t.Context(), docsbottest.TestUserID, e.id)
		require.Error(t, err)
		deleted, err := e.svc.Delete(t.Context(), docsbottest.TestUserID, e.id)
		require.NoError(t, err)
		require.True(t, deleted.RemoteKept)
		requests := 0
		tr.match = func(*http.Request) bool { requests++; return false }

		e.upload(t)

		require.Zero(t, requests)
		require.Empty(t, disk.files)
	})
}
