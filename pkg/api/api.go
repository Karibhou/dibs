// Package api implements the Dibs JSON API: author-scoped idea CRUD and
// the repo-registry endpoints. All handlers assume auth.Middleware has run
// and an identity is on the context.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hivecommons/dibs/pkg/auth"
	"github.com/hivecommons/dibs/pkg/intake"
	"github.com/hivecommons/dibs/pkg/match"
	"github.com/hivecommons/dibs/pkg/notify"
	"github.com/hivecommons/dibs/pkg/ratelimit"
	"github.com/hivecommons/dibs/pkg/registry"
	"github.com/hivecommons/dibs/pkg/store"
)

// timeNow is stubbed in tests.
var timeNow = func() time.Time { return time.Now().UTC() }

// maxRequestBody bounds any request body we parse: idea body cap plus
// generous headroom for JSON framing and other fields.
const maxRequestBody = store.MaxBodyBytes + 64*1024

const adminRematchTimeout = 5 * time.Minute

// adminRematchRetention is how long a finished rematch job (and its event
// log) stays available for status polling and dry-run apply.
const adminRematchRetention = 30 * time.Minute

// API wires the store, registry, match engine, settler, and notifications
// into HTTP handlers.
type API struct {
	Store    IdeaStore
	Registry RepoRegistry
	History  RepoHistory
	News     RepoNews
	// Engine is nil when matching is disabled (Wave-2 features degrade).
	Engine Matcher
	// Settler opens credited GitHub issues; a nil-GitHub settler records
	// accepts without opening issues.
	Settler IdeaSettler
	// Issues verifies the issue URL an ideator pastes at confirm-issue
	// against GitHub (nil skips verification; production always sets it).
	Issues IssueLookup
	// Notify is the in-app notification store (nil disables).
	Notify Notifier
	// Limiter meters intake work per ideator (nil disables).
	Limiter RateLimiter

	rematchMu   sync.Mutex
	rematchJobs map[string]*adminRematchJob
	rematchSeq  int64
}

// Router is the route-registration surface Register needs. *http.ServeMux
// satisfies it; the moderation race gate passes a recorder, because ServeMux
// cannot list the patterns registered on it.
type Router interface {
	HandleFunc(pattern string, handler func(http.ResponseWriter, *http.Request))
}

// Register mounts the API routes onto mux under basePath — "" for the root,
// or a normalized "/prefix" (e.g. "/ideas"). Every non-GET route needs an
// entry in moderation_race_gate_test.go.
func (a *API) Register(mux Router, basePath string) {
	mux.HandleFunc("GET "+basePath+"/api/me", a.handleMe)
	mux.HandleFunc("GET "+basePath+"/api/me/stats", a.handleMyStats)
	mux.HandleFunc("GET "+basePath+"/api/admin/ideas", a.handleAdminIdeas)
	mux.HandleFunc("POST "+basePath+"/api/admin/ideas/{id}/moderate", a.handleAdminModerate)
	mux.HandleFunc("POST "+basePath+"/api/admin/ideas/{id}/rematch", a.handleAdminRematch)
	mux.HandleFunc("GET "+basePath+"/api/admin/ideas/{id}/rematch", a.handleAdminRematchStatus)
	mux.HandleFunc("GET "+basePath+"/api/intake/config", intake.HandleConfig)
	mux.HandleFunc("POST "+basePath+"/api/intake", a.limited(ratelimit.OpIntake, intake.HandleUpload))
	// A chunked recording is charged once, when it starts: a session is
	// transcribed at most once, and its chunks and finish spend nothing more.
	mux.HandleFunc("POST "+basePath+"/api/intake/audio", a.limited(ratelimit.OpIntake, intake.HandleChunkStart))
	mux.HandleFunc("PUT "+basePath+"/api/intake/audio/{id}/chunks/{n}", intake.HandleChunkPut)
	mux.HandleFunc("POST "+basePath+"/api/intake/audio/{id}/finish", intake.HandleChunkFinish)
	mux.HandleFunc("DELETE "+basePath+"/api/intake/audio/{id}", intake.HandleChunkAbort)
	mux.HandleFunc("GET "+basePath+"/api/ideas", a.handleListIdeas)
	mux.HandleFunc("POST "+basePath+"/api/ideas", a.limited(ratelimit.OpCreate, a.handleCreateIdea))
	mux.HandleFunc("GET "+basePath+"/api/ideas/{id}", a.handleGetIdea)
	mux.HandleFunc("PUT "+basePath+"/api/ideas/{id}", a.handleUpdateIdea)
	mux.HandleFunc("DELETE "+basePath+"/api/ideas/{id}", a.handleDeleteIdea)
	mux.HandleFunc("GET "+basePath+"/api/repos", a.handleListRepos)
	mux.HandleFunc("PUT "+basePath+"/api/repos/{org}/{repo}", a.handleUpdateRepo)
	a.registerOfferRoutes(mux, basePath)
	a.registerSettlement(mux, basePath)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// internalError records why a handler failed — the underlying error with
// the request method and route pattern (the pattern, never the raw path,
// so a private idea ID cannot reach the log) — then writes the same fixed
// 500 body these sites have always returned (hivecommons/dibs#762).
func internalError(w http.ResponseWriter, r *http.Request, err error) {
	slog.Error("api internal error", "method", r.Method, "route", r.Pattern, "err", err)
	writeError(w, http.StatusInternalServerError, "internal error")
}

// writeStoreError writes a store error's HTTP response, mapping it exactly
// as storeErrStatus does. Only the internal-error arm logs: it records the
// underlying cause before the same generic 500 body goes out.
func writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := storeErrStatus(err)
	if status == http.StatusInternalServerError {
		internalError(w, r, err)
		return
	}
	writeError(w, status, msg)
}

func identity(r *http.Request) *auth.Identity {
	return auth.FromContext(r.Context())
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

func ideaForViewer(idea *store.Idea, viewer string) *store.Idea {
	cp := *idea
	if !strings.EqualFold(cp.Author, viewer) {
		cp.SuggestionsSeenAt = time.Time{}
	}
	return &cp
}

func (a *API) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, identity(r))
}

type adminMatchSummary struct {
	Count int               `json:"count"`
	Hive  []store.Match     `json:"hive"`
	CNCF  []store.CNCFMatch `json:"cncf,omitempty"`
	Top   []struct {
		RepoID string  `json:"repoID"`
		Score  float64 `json:"score"`
	} `json:"top"`
}

type adminIdea struct {
	ID              string              `json:"id"`
	Author          string              `json:"author"`
	AuthorDisplay   string              `json:"authorDisplay,omitempty"`
	AuthorAvatar    string              `json:"authorAvatar,omitempty"`
	AuthorProvider  string              `json:"authorProvider,omitempty"`
	Title           string              `json:"title"`
	TLDR            string              `json:"tldr,omitempty"`
	Symbol          string              `json:"symbol,omitempty"`
	Visibility      string              `json:"visibility"`
	Status          string              `json:"status"`
	ModerationState string              `json:"moderationState"`
	ContentRev      int64               `json:"contentRev"`
	Reviews         []store.ReviewEvent `json:"reviews,omitempty"`
	CreatedAt       time.Time           `json:"createdAt"`
	UpdatedAt       time.Time           `json:"updatedAt"`
	Matches         adminMatchSummary   `json:"matches"`
}

type adminRematchJob struct {
	ID            string
	Status        string
	Dry           bool
	IdeaUpdatedAt time.Time
	TLDR          string
	CatalogHash   string
	Matches       adminMatchSummary
	Error         string
	FinishedAt    time.Time
	Events        []adminRematchEvent
	Next          int64
}

type adminRematchEvent struct {
	Seq int64 `json:"seq"`
	match.ProgressEvent
}

type adminRematchResponse struct {
	JobID      string              `json:"jobID,omitempty"`
	Status     string              `json:"status"`
	Dry        bool                `json:"dry"`
	TLDR       string              `json:"tldr,omitempty"`
	Matches    adminMatchSummary   `json:"matches,omitempty"`
	Error      string              `json:"error,omitempty"`
	FinishedAt time.Time           `json:"finishedAt,omitempty"`
	Events     []adminRematchEvent `json:"events,omitempty"`
	Next       int64               `json:"next"`
}

func (j *adminRematchJob) responseSince(since int64) adminRematchResponse {
	events := []adminRematchEvent{}
	for _, ev := range j.Events {
		if ev.Seq > since {
			events = append(events, ev)
		}
	}
	return adminRematchResponse{
		Status:     j.Status,
		JobID:      j.ID,
		Dry:        j.Dry,
		TLDR:       j.TLDR,
		Matches:    j.Matches,
		Error:      j.Error,
		FinishedAt: j.FinishedAt,
		Events:     events,
		Next:       j.Next,
	}
}

func summarizeMatches(matches []store.Match, cncf []store.CNCFMatch) adminMatchSummary {
	out := adminMatchSummary{Count: len(matches) + len(cncf), Hive: matches, CNCF: cncf}
	for _, m := range matches {
		if len(out.Top) >= 3 {
			break
		}
		out.Top = append(out.Top, struct {
			RepoID string  `json:"repoID"`
			Score  float64 `json:"score"`
		}{RepoID: m.RepoID, Score: m.Score})
	}
	return out
}

func (a *API) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	id := identity(r)
	if id == nil || !auth.IsAdmin(id.Username) {
		writeError(w, http.StatusForbidden, "admin access required")
		return false
	}
	return true
}

// handleAdminIdeas lists every idea for the admin review surface. An
// optional ?moderation=<state> filter narrows it to one review queue
// (e.g. pending). Unlike every other listing, it includes suppressed
// ideas with their moderation state, content revision, and review trail.
func (a *API) handleAdminIdeas(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	want := r.URL.Query().Get("moderation")
	switch want {
	case "", store.ModerationPending, store.ModerationApproved, store.ModerationFlagged, store.ModerationRejected:
	default:
		writeError(w, http.StatusBadRequest, `moderation must be "pending", "approved", "flagged", or "rejected"`)
		return
	}
	ideas, err := a.Store.ListAll()
	if err != nil {
		internalError(w, r, err)
		return
	}
	out := make([]adminIdea, 0, len(ideas))
	for _, idea := range ideas {
		if want != "" && idea.ModerationState != want {
			continue
		}
		out = append(out, adminIdea{
			ID:              idea.ID,
			Author:          idea.Author,
			AuthorDisplay:   idea.AuthorDisplay,
			AuthorAvatar:    idea.AuthorAvatar,
			AuthorProvider:  firstNonEmpty(idea.AuthorProvider, store.AuthorProvider(idea.Author)),
			Title:           idea.Title,
			TLDR:            idea.TLDR,
			Symbol:          idea.Symbol,
			Visibility:      idea.Visibility,
			Status:          idea.Status,
			ModerationState: idea.ModerationState,
			ContentRev:      idea.ContentRev,
			Reviews:         idea.Reviews,
			CreatedAt:       idea.CreatedAt,
			UpdatedAt:       idea.UpdatedAt,
			Matches:         summarizeMatches(match.CapMatches(idea.Matches), idea.CNCFMatches),
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// moderateInput is an admin moderation decision. ContentRev names the
// content revision the decision reviews — the value the admin listing
// reported. A decision naming an older revision is stale: the author edited
// the content since, and the edit already returned the idea to pending.
type moderateInput struct {
	To         string `json:"to"`
	Reason     string `json:"reason"`
	ContentRev int64  `json:"contentRev"`
}

// handleAdminModerate applies an admin moderation decision (approve, flag,
// reject, or reopen a rejection to pending). Only admins reach it; the
// moderation state machine and the revision bound live in the store.
func (a *API) handleAdminModerate(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	var in moderateInput
	if !decodeInput(w, r, &in) {
		return
	}
	switch in.To {
	case store.ModerationPending, store.ModerationApproved, store.ModerationFlagged, store.ModerationRejected:
	default:
		writeError(w, http.StatusBadRequest, `to must be "pending", "approved", "flagged", or "rejected"`)
		return
	}
	prev, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	updated, err := a.Store.Moderate(r.PathValue("id"), in.To, identity(r).Username, strings.TrimSpace(in.Reason), in.ContentRev)
	if err != nil {
		writeModerateError(w, r, err)
		return
	}
	// Tell the author what happened to their idea — the reason included,
	// so a rejection is actionable (revise to request re-review). Only a
	// decision that appended a review event notifies; an idempotent
	// re-request of the state the idea already has stays silent.
	if len(updated.Reviews) > len(prev.Reviews) {
		if msg := moderationNotice(updated, in.To); msg != "" {
			a.notifyAdd(updated.Author, notify.KindModeration, msg, updated.ID, "")
		}
	}
	writeJSON(w, http.StatusOK, updated)
}

// writeModerateError maps store.Moderate failures to responses: a stale
// decision is a conflict the admin can re-issue against the fresh revision,
// not a bad request.
func writeModerateError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrStaleReview) {
		writeError(w, http.StatusConflict, "stale review: the idea was edited since this decision started")
		return
	}
	writeStoreError(w, r, err)
}

// moderationNotice is the author-facing message for a moderation decision;
// empty when nothing changed (idempotent re-request).
func moderationNotice(idea *store.Idea, to string) string {
	if len(idea.Reviews) == 0 {
		return ""
	}
	last := idea.Reviews[len(idea.Reviews)-1]
	if last.To != to {
		return "" // no-op request; the state did not move
	}
	switch to {
	case store.ModerationApproved:
		if idea.Visibility == store.VisibilityPrivate {
			// Approval does not change visibility: a private idea stays out
			// of every public listing until its author makes it public.
			return "“" + idea.Title + "” was approved and can be offered to repos. It stays private until you make it public."
		}
		return "“" + idea.Title + "” was approved — it is now listed and can be offered to repos."
	case store.ModerationPending:
		return "“" + idea.Title + "” was reopened for review."
	default:
		msg := "“" + idea.Title + "” was " + to + " by moderation"
		if last.Reason != "" {
			msg += ": " + last.Reason
		}
		return msg + ". You can revise it to request a new review, or delete it."
	}
}

func (a *API) handleAdminRematch(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	if a.Engine == nil {
		writeError(w, http.StatusServiceUnavailable, "matching not configured")
		return
	}
	idea, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	persist := r.URL.Query().Get("dry") != "1"
	dry := !persist
	if !dry {
		a.tryApplyDryRematch(w, r, idea)
		return
	}

	a.startAdminRematch(w, r, idea, persist, dry)
}

func (a *API) startAdminRematch(w http.ResponseWriter, r *http.Request, idea *store.Idea, persist, dry bool) {
	a.rematchMu.Lock()
	if a.rematchJobs == nil {
		a.rematchJobs = map[string]*adminRematchJob{}
	}
	if existing := a.rematchJobs[idea.ID]; existing != nil && (existing.Status == "running" || existing.Status == "applying") {
		a.rematchMu.Unlock()
		writeError(w, http.StatusConflict, "rematch already running")
		return
	}
	a.pruneRematchJobsLocked(timeNow())
	a.rematchSeq++
	job := &adminRematchJob{ID: strconv.FormatInt(a.rematchSeq, 10), Status: "running", Dry: dry, IdeaUpdatedAt: idea.UpdatedAt}
	a.rematchJobs[idea.ID] = job
	res := job.responseSince(0)
	a.rematchMu.Unlock()

	go a.runAdminRematch(context.WithoutCancel(r.Context()), idea, persist, job)
	writeJSON(w, http.StatusAccepted, res)
}

// pruneRematchJobsLocked drops finished jobs older than the retention window.
// Callers must hold a.rematchMu.
func (a *API) pruneRematchJobsLocked(now time.Time) {
	cutoff := now.Add(-adminRematchRetention)
	for id, j := range a.rematchJobs {
		if j.Status == "running" || j.Status == "applying" || j.FinishedAt.IsZero() {
			continue
		}
		if j.FinishedAt.Before(cutoff) {
			delete(a.rematchJobs, id)
		}
	}
}

func (a *API) tryApplyDryRematch(w http.ResponseWriter, r *http.Request, idea *store.Idea) bool {
	a.rematchMu.Lock()
	if a.rematchJobs == nil {
		a.rematchJobs = map[string]*adminRematchJob{}
	}
	existing := a.rematchJobs[idea.ID]
	if existing != nil && (existing.Status == "running" || existing.Status == "applying") {
		a.rematchMu.Unlock()
		writeError(w, http.StatusConflict, "rematch already running")
		return true
	}
	if existing == nil || !existing.Dry || existing.Status != "done" || !idea.UpdatedAt.Equal(existing.IdeaUpdatedAt) {
		a.rematchMu.Unlock()
		writeError(w, http.StatusConflict, "no completed dry run to apply")
		return true
	}
	existing.Status = "applying"
	tldr := existing.TLDR
	catalogHash := existing.CatalogHash
	hive := append([]store.Match(nil), existing.Matches.Hive...)
	cncf := append([]store.CNCFMatch(nil), existing.Matches.CNCF...)
	a.rematchMu.Unlock()

	if err := a.Engine.PersistRematchResults(idea.ID, idea.UpdatedAt, tldr, hive, cncf, catalogHash); err != nil {
		a.rematchMu.Lock()
		existing.Status = "stale"
		a.rematchMu.Unlock()
		if errors.Is(err, match.ErrIdeaChanged) || errors.Is(err, match.ErrRepoChanged) || errors.Is(err, match.ErrCatalogChanged) {
			writeError(w, http.StatusConflict, "no completed dry run to apply")
			return true
		}
		internalError(w, r, err)
		return true
	}
	a.rematchMu.Lock()
	existing.Status = "done"
	existing.Dry = false
	existing.FinishedAt = timeNow()
	a.rematchMu.Unlock()
	writeJSON(w, http.StatusOK, adminRematchResponse{
		Status:     "done",
		Dry:        false,
		TLDR:       tldr,
		Matches:    adminMatchSummary{Count: len(hive) + len(cncf), Hive: hive, CNCF: cncf},
		FinishedAt: timeNow(),
	})
	return true
}

func (a *API) runAdminRematch(parent context.Context, idea *store.Idea, persist bool, job *adminRematchJob) {
	ctx, cancel := context.WithTimeout(parent, adminRematchTimeout)
	defer cancel()
	progress := func(ev match.ProgressEvent) {
		a.rematchMu.Lock()
		defer a.rematchMu.Unlock()
		job.Next++
		job.Events = append(job.Events, adminRematchEvent{Seq: job.Next, ProgressEvent: ev})
	}
	catalogHash := a.Engine.CatalogFingerprint()
	tldr, hive, cncf, err := a.Engine.RematchIdea(ctx, idea, persist, progress)
	a.rematchMu.Lock()
	defer a.rematchMu.Unlock()
	job.FinishedAt = timeNow()
	if err != nil {
		job.Status = "error"
		job.Error = "rematch failed"
		// The request already returned 202, so no 5xx is counted and the
		// job body stays generic: this log line is the only trace of why
		// the rematch failed (hivecommons/dibs#762).
		slog.Error("admin rematch failed", "idea_id", idea.ID, "dry_run", job.Dry, "job_id", job.ID, "err", err)
		return
	}
	job.Status = "done"
	job.TLDR = tldr
	job.CatalogHash = catalogHash
	job.Matches = adminMatchSummary{Count: len(hive) + len(cncf), Hive: hive, CNCF: cncf}
}

func (a *API) handleAdminRematchStatus(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	id := r.PathValue("id")
	since, err := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	if err != nil && r.URL.Query().Get("since") != "" {
		writeError(w, http.StatusBadRequest, "invalid since")
		return
	}
	wantJob := r.URL.Query().Get("job")
	a.rematchMu.Lock()
	a.pruneRematchJobsLocked(timeNow())
	job := a.rematchJobs[id]
	var res adminRematchResponse
	if job != nil && (wantJob == "" || job.ID == wantJob) {
		res = job.responseSince(since)
	}
	a.rematchMu.Unlock()
	if job == nil {
		writeError(w, http.StatusNotFound, "rematch job not found")
		return
	}
	if wantJob != "" && job.ID != wantJob {
		writeError(w, http.StatusConflict, "stale rematch job")
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// ideaInput is the client-writable subset of an idea.
type ideaInput struct {
	Title      string `json:"title"`
	Body       string `json:"body"`
	Visibility string `json:"visibility"`
	Status     string `json:"status"`
}

func decodeInput(w http.ResponseWriter, r *http.Request, v any) bool {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBody+1))
	if err != nil {
		writeError(w, http.StatusBadRequest, "reading request body")
		return false
	}
	if len(body) > maxRequestBody {
		writeError(w, http.StatusRequestEntityTooLarge, "request body too large")
		return false
	}
	if err := json.Unmarshal(body, v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func storeErrStatus(err error) (int, string) {
	var ve *store.ValidationError
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "idea not found"
	case errors.As(err, &ve):
		return http.StatusBadRequest, ve.Msg
	default:
		return http.StatusInternalServerError, "internal error"
	}
}

// handleListIdeas lists ideas. ?scope=public returns everyone's PUBLIC ideas;
// the default scope=mine returns the caller's own ideas (any visibility).
// Private ideas can therefore only ever surface to their author.
func (a *API) handleListIdeas(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	switch scope := r.URL.Query().Get("scope"); scope {
	case "", "mine":
		ideas, err := a.Store.ListByAuthor(id.Username)
		if err != nil {
			internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, ideas)
	case "public":
		ideas, err := a.Store.ListPublic()
		if err != nil {
			internalError(w, r, err)
			return
		}
		out := make([]*store.Idea, 0, len(ideas))
		for _, idea := range ideas {
			out = append(out, a.publicIdeaView(idea, id.Username))
		}
		writeJSON(w, http.StatusOK, out)
	default:
		writeError(w, http.StatusBadRequest, `scope must be "mine" or "public"`)
	}
}

func (a *API) handleCreateIdea(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	var in ideaInput
	if !decodeInput(w, r, &in) {
		return
	}
	if in.Status != "" && in.Status != store.StatusDraft && in.Status != store.StatusOffered {
		writeError(w, http.StatusBadRequest, `status must be "draft" or "offered"`)
		return
	}
	idea := &store.Idea{
		Author:         id.Username,
		AuthorDisplay:  id.DisplayName,
		AuthorAvatar:   id.AvatarURL,
		AuthorProvider: store.AuthorProvider(id.Username),
		Title:          in.Title,
		Body:           in.Body,
		Visibility:     in.Visibility,
		Status:         in.Status,
	}
	if idea.AuthorDisplay == "" {
		idea.AuthorDisplay = id.Username
	}
	if err := a.Store.Create(idea); err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, idea)
}

// loadAuthorized fetches an idea and enforces access. Reads follow
// store.Idea.ReadableBy, the rule shared with the MCP get_idea tool. Writes
// (mustOwn) are author-only, admins included. An idea the caller may not
// read is a 404, so its existence doesn't leak; a refused write is a 403
// only when anyone could read the idea anyway.
func (a *API) loadAuthorized(w http.ResponseWriter, r *http.Request, mustOwn bool) *store.Idea {
	id := identity(r)
	idea, err := a.Store.Get(r.PathValue("id"))
	if err != nil {
		writeStoreError(w, r, err)
		return nil
	}
	if strings.EqualFold(idea.Author, id.Username) {
		return idea
	}
	if !mustOwn && idea.ReadableBy(id.Username, auth.IsAdmin(id.Username), registry.OwnedBy(a.Registry, id.Username)) {
		return idea
	}
	if mustOwn && idea.PubliclyReadable() {
		writeError(w, http.StatusForbidden, "not the author")
	} else {
		writeError(w, http.StatusNotFound, "idea not found")
	}
	return nil
}

// moderationBlockMsg explains why a moderation-suppressed idea cannot take
// a downstream action (offer, launch, confirm, matching); empty when the
// idea is approved.
func moderationBlockMsg(idea *store.Idea) string {
	switch idea.ModerationState {
	case store.ModerationPending, store.ModerationFlagged:
		return "idea is awaiting moderation review"
	case store.ModerationRejected:
		return "idea was rejected by moderation — revise it to request a new review"
	}
	return ""
}

// requireApproved is moderationBlockMsg as an error, for use inside
// Store.Mutate. The copy a handler loaded can predate an admin decision or an
// edit that committed while the request was in flight, so every downstream
// write checks the stored record again (hivecommons/dibs#800).
func requireApproved(idea *store.Idea) error {
	if msg := moderationBlockMsg(idea); msg != "" {
		return &store.ValidationError{Msg: msg}
	}
	return nil
}

// requireDecidable refuses a repo-side decision on a suppressed idea with the
// same not-found a missing idea gets. The author (who may own the repo) and
// admins pass through. Like requireApproved, it runs again on the stored
// record inside Store.Mutate.
func requireDecidable(idea *store.Idea, viewer string) error {
	if !idea.ModerationApproved() && !strings.EqualFold(idea.Author, viewer) && !auth.IsAdmin(viewer) {
		return store.ErrNotFound
	}
	return nil
}

func (a *API) handleGetIdea(w http.ResponseWriter, r *http.Request) {
	if idea := a.loadAuthorized(w, r, false); idea != nil {
		writeJSON(w, http.StatusOK, a.publicIdeaView(idea, identity(r).Username))
	}
}

// publicIdeaView scopes an idea to a viewer who may not be its author: the
// author-only match state is dropped, pending offers are kept only for
// repos the viewer owns, and the moderation review trail is kept only for
// the author (admins read it through the admin listing).
func (a *API) publicIdeaView(idea *store.Idea, viewer string) *store.Idea {
	cp := ideaForViewer(idea, viewer)
	if strings.EqualFold(cp.Author, viewer) {
		return cp
	}
	cp.Matches = nil
	cp.CNCFMatches = nil
	cp.PassedRepos = nil
	cp.Reviews = nil
	cp.Offers = cp.OffersVisibleTo(registry.OwnedBy(a.Registry, viewer))
	return cp
}

func (a *API) handleUpdateIdea(w http.ResponseWriter, r *http.Request) {
	idea := a.loadAuthorized(w, r, true)
	if idea == nil {
		return
	}
	var in ideaInput
	if !decodeInput(w, r, &in) {
		return
	}
	if in.Status != "" && in.Status != store.StatusDraft && in.Status != store.StatusOffered {
		writeError(w, http.StatusBadRequest, `status must be "draft" or "offered"`)
		return
	}
	// Apply the edit inside Store.Mutate so every rule — the settled
	// freeze, the lifecycle state machine, the match-cache invalidation —
	// runs against the STORED record, not the copy loadAuthorized returned
	// before the request body was read. That copy can predate a concurrent
	// decline or rematch that commits while the client is still sending
	// the body; writing it back whole would undo the decline (the echoed
	// status passes CanTransition a second time) or revert fresh matches
	// (hivecommons/dibs#765). Store.Update stays for its other callers.
	preReadStatus := idea.Status
	updated, err := a.Store.Mutate(idea.ID, true, func(i *store.Idea) error {
		// Only content edits are metered; visibility and status changes are
		// not. Reserving here compares against the stored record, so a
		// concurrent edit cannot make a content change look like a no-op.
		if in.Title != i.Title || in.Body != i.Body {
			if err := a.reserve(r, ratelimit.OpEdit); err != nil {
				return err
			}
		}
		// A settled idea's title and body are what the credit wall shows
		// for the filed issue; they stay frozen (hivecommons/dibs#344),
		// checked against the stored record so a concurrent settle cannot
		// be raced past.
		if i.Status == store.StatusSettled && (in.Title != i.Title || in.Body != i.Body) {
			return &store.ValidationError{Msg: "a settled idea's title and body cannot be edited"}
		}
		// Enforce the lifecycle state machine on the update path too:
		// without this, a settled idea could be reverted to draft —
		// dropping it from the public credit wall while keeping its
		// accepted offers, launch target, and issue URL
		// (hivecommons/dibs#153), and a concurrent accept or settle could
		// be overwritten by the stale copy (hivecommons/dibs#345). A
		// status equal to the pre-read one is an echo of the copy the
		// client loaded, not a requested change: when the stored status
		// moved since (a repo owner declined), the stored status is the
		// fresher fact and wins (hivecommons/dibs#765).
		switch {
		case in.Status == "" || in.Status == i.Status:
			// Not named, or a no-op: keep the stored status.
		case in.Status == preReadStatus:
			// Echo of a stale copy: keep the stored status.
		case !store.CanTransition(i.Status, in.Status):
			return &store.ValidationError{Msg: "cannot change status " + i.Status + " to " + in.Status}
		default:
			i.Status = in.Status
		}
		if in.Title != i.Title || in.Body != i.Body {
			i.Title = in.Title
			i.Body = in.Body
			// A content edit invalidates the cached TLDR and matches so
			// the match engine recomputes them (mirrors Store.Update).
			i.TLDR = ""
			i.Matches = []store.Match{}
			i.CNCFMatches = []store.CNCFMatch{}
			i.CNCFCatalogHash = ""
			i.MatchesUpdatedAt = time.Time{}
			i.SuggestionsSeenAt = time.Time{}
		}
		i.Visibility = in.Visibility
		// Pin a legacy settle time before Mutate moves UpdatedAt, or the
		// credit wall re-dates the idea to this edit.
		if i.Status == store.StatusSettled && i.SettledAt.IsZero() {
			i.SettledAt = i.UpdatedAt
		}
		return nil
	})
	if writeRateLimitError(w, r, err) {
		return
	}
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, updated)
}

func (a *API) handleDeleteIdea(w http.ResponseWriter, r *http.Request) {
	idea := a.loadAuthorized(w, r, true)
	if idea == nil {
		return
	}
	if err := a.Store.Delete(idea.ID); err != nil {
		writeStoreError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleListRepos lists repo profiles. Default: repos accepting ideas.
// ?scope=mine lists the caller's own repos (for the "For repos" page).
// ?scope=all lists everything.
func (a *API) handleListRepos(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	switch scope := r.URL.Query().Get("scope"); scope {
	case "", "accepting":
		writeJSON(w, http.StatusOK, registry.PublicProfiles(a.Registry.List(true)))
	case "all":
		writeJSON(w, http.StatusOK, registry.PublicProfiles(a.Registry.List(false)))
	case "mine":
		writeJSON(w, http.StatusOK, a.Registry.ListByOwner(id.Username))
	default:
		writeError(w, http.StatusBadRequest, `scope must be "accepting", "all", or "mine"`)
	}
}

func (a *API) handleUpdateRepo(w http.ResponseWriter, r *http.Request) {
	id := identity(r)
	repoID := r.PathValue("org") + "/" + r.PathValue("repo")
	var upd registry.OwnerUpdate
	if !decodeInput(w, r, &upd) {
		return
	}
	rp, err := a.Registry.ApplyOwnerUpdate(repoID, id.Username, upd)
	switch {
	case errors.Is(err, registry.ErrNotFound):
		writeError(w, http.StatusNotFound, "repo not found")
	case errors.Is(err, registry.ErrForbidden):
		writeError(w, http.StatusForbidden, "only the repo owner can edit its profile")
	case err != nil:
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeJSON(w, http.StatusOK, rp)
	}
}
