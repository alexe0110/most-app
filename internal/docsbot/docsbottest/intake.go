package docsbottest

import (
	"context"

	"github.com/alexe0110/most-app/internal/docsbot"
)

// Admit mirrors the transaction: mu stands for the owner lock, a duplicate wins
// over every limit, and the counts go to the same limits.Verdict.
func (r *FakeRepo) Admit(_ context.Context, in docsbot.IncomingFile, limits docsbot.IntakeLimits) (docsbot.Admission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.GoneUsers[in.UserID] {
		return docsbot.Admission{}, docsbot.ErrNotFound
	}
	var st docsbot.IntakeStats
	for _, d := range r.Docs {
		if d.UserID != in.UserID {
			continue
		}
		if d.TgFileUniqueID == in.FileUniqueID {
			return docsbot.Admission{Outcome: docsbot.AdmissionDuplicate, Doc: d}, nil
		}
		st.Total++
		if d.Status == docsbot.StatusPending {
			st.Pending++
		}
		if d.CreatedAt.After(limits.RecentSince) {
			st.Recent++
		}
	}
	if out := limits.Verdict(st); out != docsbot.AdmissionCreated {
		return docsbot.Admission{Outcome: out}, nil
	}
	doc := r.seedLocked(docsbot.Document{
		UserID: in.UserID, Status: docsbot.StatusPending, Kind: in.Kind, Title: in.Title,
		TgFileID: in.FileID, TgFileUniqueID: in.FileUniqueID, BackupStatus: docsbot.BackupNone,
		MediaGroupID: in.MediaGroupID, FileSize: in.FileSize, PageCount: in.PageCount, Width: in.Width, Height: in.Height, MIME: in.MIME,
	})
	return docsbot.Admission{Outcome: docsbot.AdmissionCreated, Doc: doc}, nil
}

// takenAutoTitlesLocked mirrors TakenAutoTitles: the automatic title candidates
// of base that the user's saved documents in cat use. The caller holds mu.
func (r *FakeRepo) takenAutoTitlesLocked(user docsbot.UserID, cat docsbot.Category, base string) []string {
	candidate := map[string]bool{}
	for _, c := range docsbot.AutoTitleCandidates(base) {
		candidate[c] = true
	}
	var out []string
	for _, d := range r.Docs {
		if d.UserID == user && d.Category == cat && d.Status == docsbot.StatusSaved && candidate[d.Title] {
			out = append(out, d.Title)
		}
	}
	return out
}
