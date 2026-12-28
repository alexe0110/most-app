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
	if err := r.AdmitErrs[in.FileUniqueID]; err != nil {
		return docsbot.Admission{}, err
	}
	var st docsbot.IntakeStats
	for _, d := range r.Docs {
		if d.UserID != in.UserID {
			continue
		}
		if d.TgFileUniqueID == in.FileUniqueID {
			return docsbot.Admission{Outcome: docsbot.AdmissionDuplicate, Doc: r.askAgainLocked(d, in.MediaGroupID)}, nil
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

// askAgainLocked mirrors what sending a file again does to its document. The caller
// holds mu.
func (r *FakeRepo) askAgainLocked(d docsbot.Document, group string) docsbot.Document {
	if d.Status != docsbot.StatusPending {
		return d
	}
	if group != "" && d.MediaGroupID != "" && d.MediaGroupID != group {
		for _, sibling := range r.pendingAlbumLocked(d.UserID, d.MediaGroupID) {
			sibling.MediaGroupID, sibling.CreatedAt = group, r.nowLocked()
			r.Docs[sibling.ID] = sibling
		}
		return r.Docs[d.ID]
	}
	if group != "" {
		d.MediaGroupID = group
	}
	d.CreatedAt = r.nowLocked()
	r.Docs[d.ID] = d
	return d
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
