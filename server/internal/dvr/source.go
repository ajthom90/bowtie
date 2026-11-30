package dvr

import (
	"context"
	"errors"
	"io"
	"log"

	"github.com/ajthom90/bowtie/server/internal/store"
	"github.com/ajthom90/bowtie/server/internal/stream"
)

// IngestSource records from the shared channel ingest, so a recording and
// live viewers of the same channel use one tuner.
type IngestSource struct {
	Ingest    *stream.IngestManager
	StreamURL func(store.Channel) (string, error)
	// Reclaim, when set, frees tuners held only by idle live streams (no
	// viewers) and reports how many it freed. Open calls it once when every
	// tuner is busy, then retries.
	Reclaim func() int
}

// Open attaches to the channel's ingest.
func (s IngestSource) Open(ctx context.Context, ch store.Channel) (io.ReadCloser, error) {
	url, err := s.StreamURL(ch)
	if err != nil {
		return nil, err
	}
	sub, err := s.Ingest.Attach(ctx, ch.ID, url)
	if errors.Is(err, stream.ErrTunersBusy) && s.Reclaim != nil && s.Reclaim() > 0 {
		log.Printf("dvr: channel %d: all tuners in use; released idle live streams, retrying", ch.ID)
		sub, err = s.Ingest.Attach(ctx, ch.ID, url)
	}
	if err != nil {
		return nil, err
	}
	return subReader{sub}, nil
}

type subReader struct{ sub *stream.IngestSub }

func (r subReader) Read(p []byte) (int, error) { return r.sub.R.Read(p) }
func (r subReader) Close() error               { return r.sub.Close() }
