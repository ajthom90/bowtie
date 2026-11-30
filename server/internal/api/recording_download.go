package api

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/ajthom90/bowtie/server/internal/auth"
	"github.com/ajthom90/bowtie/server/internal/dvr"
	"github.com/ajthom90/bowtie/server/internal/store"
	"github.com/ajthom90/bowtie/server/internal/stream"
)

// handlePrepareDownload serves POST /api/v1/recordings/{id}/download
// ({quality}): prepare a ready recording's MP4 for offline viewing and report
// its state. Clients call it again until the state is ready.
func (s *Server) handlePrepareDownload(w http.ResponseWriter, r *http.Request) {
	if !s.dvrReady(w) {
		return
	}
	claims, _ := auth.ClaimsFrom(r.Context())
	id, err := parsePathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid recording id")
		return
	}
	req := struct {
		Quality string `json:"quality"`
	}{}
	if err := decodeJSON(r, &req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Quality == "" {
		req.Quality = dvr.DownloadOriginal
	}
	if req.Quality != dvr.DownloadOriginal {
		writeError(w, http.StatusBadRequest, "quality must be \"original\"")
		return
	}
	rec, err := s.deps.Store.RecordingByID(id)
	if err != nil {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	if rec.State != store.RecReady {
		writeError(w, http.StatusConflict, "this recording isn't ready to play yet")
		return
	}
	if p := s.callerPolicy(r); !p.ChannelAllowed(rec.ChannelID) {
		writeParentalBlock(w, "Blocked by parental controls (this channel isn't allowed)")
		return
	} else if !p.ProgramAllowed(rec.Rating) {
		writeParentalBlock(w, p.Reason(rec.Rating))
		return
	}
	st, err := s.deps.DVR.PrepareDownload(rec, req.Quality)
	switch {
	case errors.Is(err, dvr.ErrNoSpace):
		writeError(w, http.StatusInsufficientStorage, err.Error())
		return
	case errors.Is(err, dvr.ErrDownloadsOff):
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	case errors.Is(err, dvr.ErrNotReady):
		writeError(w, http.StatusConflict, "this recording isn't ready to play yet")
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "failed to prepare download")
		return
	}
	switch st.State {
	case dvr.DownloadReady:
		tok := stream.SignStreamToken(s.deps.StreamTokenSecret, recTokenSubject(id), time.Now().UTC().Add(streamTokenTTL))
		pos, _ := s.deps.Store.RecordingPosition(id, claims.UserID)
		writeJSON(w, http.StatusOK, map[string]any{
			"state":       st.State,
			"quality":     req.Quality,
			"url":         fmt.Sprintf("/api/v1/recordings/%d/download/%s?token=%s", id, dvr.DownloadFileName(req.Quality), tok),
			"sizeBytes":   st.SizeBytes,
			"fileName":    downloadFileName(rec),
			"durationSec": rec.DurationSec,
			"positionSec": pos,
		})
	case dvr.DownloadFailed:
		writeJSON(w, http.StatusOK, map[string]any{"state": st.State, "quality": req.Quality, "error": st.Error})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"state": st.State, "quality": req.Quality, "progress": st.Progress})
	}
}

// downloadFileRe: the files GET .../download/{file} serves.
var downloadFileRe = regexp.MustCompile(`^(original)\.mp4$`)

// handleDownloadFile serves GET /api/v1/recordings/{id}/download/{file}?token=…
// (Range requests resume a download).
func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	if !s.dvrReady(w) {
		return
	}
	id, err := parsePathID(r, "id")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid recording id")
		return
	}
	m := downloadFileRe.FindStringSubmatch(r.PathValue("file"))
	if m == nil {
		writeError(w, http.StatusNotFound, "file not found")
		return
	}
	sub, err := stream.VerifyStreamToken(s.deps.StreamTokenSecret, r.URL.Query().Get("token"), time.Now().UTC())
	if err != nil || sub != recTokenSubject(id) {
		writeError(w, http.StatusForbidden, "invalid token")
		return
	}
	rec, err := s.deps.Store.RecordingByID(id)
	if err != nil || rec.State != store.RecReady {
		writeError(w, http.StatusNotFound, "recording not found")
		return
	}
	path, err := s.deps.DVR.DownloadFile(rec, m[1])
	if err != nil {
		writeError(w, http.StatusNotFound, "this download isn't prepared; ask for it again")
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "this download isn't prepared; ask for it again")
		return
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to read download")
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "private, no-transform")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": downloadFileName(rec)}))
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

var fileNameUnsafe = regexp.MustCompile(`[\x00-\x1f\x7f/\\:*?"<>|]+`)

// downloadFileName is a readable, filesystem-safe name: "Title - Episode
// (2026-11-28).mp4".
func downloadFileName(r store.Recording) string {
	name := r.Title
	if r.Subtitle != "" {
		name += " - " + r.Subtitle
	}
	name = strings.TrimSpace(fileNameUnsafe.ReplaceAllString(name, " "))
	if len(name) > 120 {
		name = strings.TrimSpace(name[:120])
	}
	if name == "" {
		name = "Recording"
	}
	if !r.Start.IsZero() {
		name += " (" + r.Start.Local().Format("2006-01-02") + ")"
	}
	return name + ".mp4"
}
