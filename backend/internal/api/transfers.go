package api

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"ledcast/internal/model"
	"ledcast/internal/transfer"
)

// maxChunkBody — верхний предел тела одного push-чанка (64 MiB + запас).
const maxChunkBody = (64 << 20) + 4096

// announceReq — тело POST /api/transfers (spec_3 §6.1).
type announceReq struct {
	Name      string `json:"name"`
	Size      int64  `json:"size"`
	SHA256    string `json:"sha256"`
	ChunkSize int64  `json:"chunkSize"`
	Kind      string `json:"kind"`
	Source    *struct {
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	} `json:"source"`
	Chunks []struct {
		Idx    int    `json:"idx"`
		Size   int64  `json:"size"`
		SHA256 string `json:"sha256"`
	} `json:"chunks"`
}

// transferView — Transfer + вычисляемый прогресс (spec_3 §6.5).
type transferView struct {
	model.Transfer
	Percent     float64 `json:"percent"`
	ChunksDone  int     `json:"chunksDone"`
	ChunksTotal int     `json:"chunksTotal"`
}

func (s *server) transferView(t model.Transfer) transferView {
	total := 0
	if t.ChunkSize > 0 {
		total = int((t.Size + t.ChunkSize - 1) / t.ChunkSize)
	}
	done := 0
	if d, _, err := s.d.Store.ChunkState(t.ID); err == nil {
		done = len(d)
	}
	pct := 0.0
	if t.Size > 0 {
		pct = float64(t.Received) / float64(t.Size) * 100
	}
	return transferView{Transfer: t, Percent: round1(pct), ChunksDone: done, ChunksTotal: total}
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

func (s *server) announceTransfer(w http.ResponseWriter, r *http.Request) {
	if s.d.Transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfers not configured")
		return
	}
	var req announceReq
	if err := decodeJSON(r, &req); err != nil {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad json: "+err.Error(), nil)
		return
	}
	in := transfer.AnnounceInput{
		Name: req.Name, Size: req.Size, SHA256: req.SHA256,
		ChunkSize: req.ChunkSize, Kind: req.Kind,
	}
	if req.Source != nil {
		in.SourceURL = req.Source.URL
		in.Headers = req.Source.Headers
	}
	if len(req.Chunks) > 0 {
		in.Chunks = map[int]string{}
		for _, c := range req.Chunks {
			if c.SHA256 != "" {
				in.Chunks[c.Idx] = c.SHA256
			}
		}
	}
	t, f := s.d.Transfers.Announce(in)
	if f != nil {
		writeFault(w, f)
		return
	}
	writeJSON(w, http.StatusCreated, s.transferView(t))
}

func (s *server) listTransfers(w http.ResponseWriter, _ *http.Request) {
	ts, err := s.d.Store.ListTransfers()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "list transfers failed")
		return
	}
	out := make([]transferView, 0, len(ts))
	for _, t := range ts {
		out = append(out, s.transferView(t))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) getTransfer(w http.ResponseWriter, r *http.Request) {
	t, err := s.d.Store.GetTransfer(chi.URLParam(r, "id"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "NOT_FOUND", "transfer not found", nil)
		return
	}
	writeJSON(w, http.StatusOK, s.transferView(t))
}

func (s *server) deleteTransfer(w http.ResponseWriter, r *http.Request) {
	if s.d.Transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfers not configured")
		return
	}
	if f := s.d.Transfers.Cancel(chi.URLParam(r, "id")); f != nil {
		writeFault(w, f)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) putTransferChunk(w http.ResponseWriter, r *http.Request) {
	if s.d.Transfers == nil {
		writeError(w, http.StatusServiceUnavailable, "transfers not configured")
		return
	}
	id := chi.URLParam(r, "id")
	idx, err := strconv.Atoi(chi.URLParam(r, "idx"))
	if err != nil || idx < 0 {
		writeAPIError(w, http.StatusBadRequest, "BAD_REQUEST", "bad chunk index", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxChunkBody)
	t, f := s.d.Transfers.ReceiveChunk(id, idx, r.Header.Get("X-Chunk-Sha256"), r.Body)
	if f != nil {
		writeFault(w, f)
		return
	}
	writeJSON(w, http.StatusOK, s.transferView(t))
}

func writeFault(w http.ResponseWriter, f *transfer.Fault) {
	writeAPIError(w, f.Status, f.Code, f.Msg, f.Extra)
}
