package stream

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	deviceConnectTimeout = 5 * time.Second
	// deviceHeaderTimeout bounds the wait for the device's response headers.
	// The HDHomeRun answers 806/807 after ~10s, so this must stay above that;
	// it must also stay under the 15s "hung device fails fast" bound.
	deviceHeaderTimeout = 12 * time.Second
)

// NewHTTPDial returns a DialFunc with connect and response-header timeouts and
// no overall timeout (the body is a live stream). A non-2xx response is an
// error, classified by X-HDHomeRun-Error (see DeviceError).
func NewHTTPDial(connectTimeout, headerTimeout time.Duration) DialFunc {
	client := &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: connectTimeout}).DialContext,
		ResponseHeaderTimeout: headerTimeout,
	}}
	return func(ctx context.Context, rawURL string) (io.ReadCloser, int, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return nil, 0, err
		}
		resp, err := client.Do(req)
		if err != nil {
			return nil, 0, err
		}
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			_ = resp.Body.Close()
			return nil, resp.StatusCode, &DeviceError{Status: resp.StatusCode, Reason: resp.Header.Get("X-HDHomeRun-Error")}
		}
		return resp.Body, resp.StatusCode, nil
	}
}

// HTTPDial is the production DialFunc.
var HTTPDial = NewHTTPDial(deviceConnectTimeout, deviceHeaderTimeout)

// ingestIdleTimeout: a device streams continuously once tuned, so this long
// without a byte means the connection is dead (silent device or a reset the
// kernel dropped). The body is closed and the normal reconnect path runs.
const ingestIdleTimeout = 8 * time.Second

// ingestNoSignalRetry caps the reconnect backoff while the tuner answers
// "no signal" (806/807): a real HDHomeRun takes ~10s to give that answer, so
// retrying this soon after it costs little and resumes playback within ~2s of
// the signal returning instead of after a doubled backoff of up to 30s.
const ingestNoSignalRetry = 2 * time.Second

// ErrTunersBusy is returned when a device dial reports HTTP 503 (all tuners in
// use). Handlers map it via errors.Is to the standard tuners-busy 503 payload.
var ErrTunersBusy = errors.New("all tuners in use")

// ErrNoSignal is returned when the device tuned but could not deliver the
// channel (HDHomeRun 806 Tune Failed / 807 No Video Data): weak or no signal.
var ErrNoSignal = errors.New("no signal")

// DeviceError is a non-2xx device response. Reason is the X-HDHomeRun-Error
// header ("807 No Video Data"), empty when the device sent none.
type DeviceError struct {
	Status int
	Reason string
}

func (e *DeviceError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("device returned HTTP %d: %s", e.Status, e.Reason)
	}
	return fmt.Sprintf("device returned HTTP %d", e.Status)
}

// Is classifies the error: 806/807 → ErrNoSignal; any other 503 (805 or no
// header) → ErrTunersBusy.
func (e *DeviceError) Is(target error) bool {
	noSignal := strings.HasPrefix(e.Reason, "806") || strings.HasPrefix(e.Reason, "807")
	switch target {
	case ErrNoSignal:
		return noSignal
	case ErrTunersBusy:
		return e.Status == http.StatusServiceUnavailable && !noSignal
	}
	return false
}

// DialFunc opens a device stream. It returns the body, the HTTP status code
// (0 when not applicable), and an error. A 503 status maps to ErrTunersBusy.
type DialFunc func(ctx context.Context, url string) (io.ReadCloser, int, error)

const (
	ingestChunkSize = 64 * 1024
	// ingestJoinBufMax bounds the join buffer (tables + the stream since the
	// join point): a 19 Mbps MPEG-2 GOP fits.
	ingestJoinBufMax = 4 << 20
	// keyScanBytes is how much of each video PES payload is scanned for a
	// key (SEI before the IDR can be a few hundred bytes).
	keyScanBytes = 16 * 184
	// ingestSubQueueMax bounds each transcoder's backlog (≈7s at 19 Mbps);
	// beyond it the oldest data is dropped instead of cutting FFmpeg off.
	ingestSubQueueMax = 16 << 20
	// ingestSubStuckTimeout: a transcoder that takes no bytes for this long
	// while data waits is drained: its backlog is dropped and it gets the
	// stream headers again.
	ingestSubStuckTimeout = 30 * time.Second
	// ingestSubKillGrace: a drained transcoder that still takes no bytes for
	// this long is hung (a wedged encoder); its input is closed and the
	// manager kills and restarts it.
	ingestSubKillGrace = 30 * time.Second
	ingestTailDuration = 5 * time.Second
	ingestReconnectMin = 1 * time.Second
	ingestReconnectMax = 30 * time.Second
	ingestGiveUpAfter  = 60 * time.Second
	tsPacketSize       = 188
	tsSyncByte         = 0x47
	tsPIDPAT           = 0
)

// Reception states, learned from real tunes (the HDHomeRun reports signal only
// for a channel it is tuned to, so Bowtie remembers each channel's last result).
const (
	ReceptionOK       = "ok"
	ReceptionNoSignal = "noSignal"
)

// Reception is a channel's last tune outcome.
type Reception struct {
	State     string
	CheckedAt time.Time
}

// IngestManager owns per-channel device streams and fans MPEG-TS out to
// process-scoped IngestSubs. One device dial per channel (single-flight).
type IngestManager struct {
	dial  DialFunc
	now   func() time.Time
	after func(time.Duration) <-chan time.Time

	attachCalls atomic.Int64

	// chunkAck, if set, runs after each device chunk has been fanned out.
	// Tests wait on it before advancing a fake clock. Nil outside tests.
	chunkAck atomic.Pointer[func()]

	mu       sync.Mutex
	channels map[int64]*channelIngest
	stopped  bool

	recMu     sync.Mutex
	reception map[int64]Reception
}

// IngestOption configures NewIngestManager.
type IngestOption func(*IngestManager)

// WithIngestClock injects now/after for tests. ALL ingest timing (idle watchdog, stuck rule, tail,
// reconnect backoff, give-up) must use these — never wall time.
func WithIngestClock(now func() time.Time, after func(time.Duration) <-chan time.Time) IngestOption {
	return func(im *IngestManager) {
		if now != nil {
			im.now = now
		}
		if after != nil {
			im.after = after
		}
	}
}

// NewIngestManager constructs an IngestManager. dial is required.
func NewIngestManager(dial DialFunc, opts ...IngestOption) *IngestManager {
	im := &IngestManager{
		dial:      dial,
		now:       func() time.Time { return time.Now().UTC() },
		after:     time.After,
		channels:  make(map[int64]*channelIngest),
		reception: make(map[int64]Reception),
	}
	for _, opt := range opts {
		opt(im)
	}
	return im
}

// Reception returns a channel's last tune outcome; false if never tuned.
func (im *IngestManager) Reception(channelID int64) (Reception, bool) {
	im.recMu.Lock()
	defer im.recMu.Unlock()
	r, ok := im.reception[channelID]
	return r, ok
}

func (im *IngestManager) noteReception(channelID int64, state string) {
	im.recMu.Lock()
	defer im.recMu.Unlock()
	im.reception[channelID] = Reception{State: state, CheckedAt: im.now()}
}

// AttachCalls returns how many times Attach has been entered (test instrumentation).
func (im *IngestManager) AttachCalls() int64 {
	return im.attachCalls.Load()
}

// Attach joins or creates the per-channel ingest and returns a process-scoped
// sub. Concurrent Attaches for one channel single-flight the dial.
// HTTP 503 from dial → ErrTunersBusy (errors.Is-able).
func (im *IngestManager) Attach(ctx context.Context, channelID int64, url string) (*IngestSub, error) {
	im.attachCalls.Add(1)

	im.mu.Lock()
	if im.stopped {
		im.mu.Unlock()
		return nil, errors.New("ingest manager shutdown")
	}
	ch := im.channels[channelID]
	if ch == nil {
		ch = newChannelIngest(im, channelID)
		im.channels[channelID] = ch
	}
	im.mu.Unlock()

	sub, err := ch.attach(ctx, url)
	if errors.Is(err, errIngestReleased) {
		// ReleaseIdle dropped this channel between the lookup and attach:
		// start over on a fresh channelIngest.
		return im.Attach(ctx, channelID, url)
	}
	return sub, err
}

// errIngestReleased: attach reached a channelIngest that ReleaseIdle already
// closed and dropped from the map. Attach retries with a new one.
var errIngestReleased = errors.New("ingest released")

// ReleaseIdle closes, at once, every device stream that has no subscribers
// (a channel in its post-last-Close tail), so its tuner is free for another
// channel. Channels that are dialing are skipped. It returns how many device
// streams it closed.
func (im *IngestManager) ReleaseIdle() int {
	im.mu.Lock()
	defer im.mu.Unlock()
	n := 0
	for id, ch := range im.channels {
		// attach holds c.mu for the whole dial; a dialing channel isn't idle.
		if !ch.mu.TryLock() {
			continue
		}
		if ch.running && len(ch.subs) == 0 {
			ch.teardownLocked()
			ch.released = true
			delete(im.channels, id)
			n++
		}
		ch.mu.Unlock()
	}
	return n
}

// ActiveChannels returns channel IDs with an open device connection (including
// the 5s post-last-Close tail).
func (im *IngestManager) ActiveChannels() []int64 {
	// Snapshot under im.mu, then ask each channel without holding it: a
	// channel that is dialing holds its own lock for up to the dial timeout.
	im.mu.Lock()
	ids := make([]int64, 0, len(im.channels))
	chs := make([]*channelIngest, 0, len(im.channels))
	for id, ch := range im.channels {
		ids = append(ids, id)
		chs = append(chs, ch)
	}
	im.mu.Unlock()
	out := make([]int64, 0, len(chs))
	for i, ch := range chs {
		if ch.isActive() {
			out = append(out, ids[i])
		}
	}
	return out
}

// Shutdown closes every channel and rejects further Attach calls.
func (im *IngestManager) Shutdown() {
	im.mu.Lock()
	if im.stopped {
		im.mu.Unlock()
		return
	}
	im.stopped = true
	chs := make([]*channelIngest, 0, len(im.channels))
	for _, ch := range im.channels {
		chs = append(chs, ch)
	}
	im.channels = make(map[int64]*channelIngest)
	im.mu.Unlock()

	for _, ch := range chs {
		ch.shutdown()
	}
}

func (im *IngestManager) removeChannel(channelID int64, ch *channelIngest) {
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.channels[channelID] == ch {
		delete(im.channels, channelID)
	}
}

// SubCount returns the number of subscribers on a channel (0 if none).
func (im *IngestManager) SubCount(channelID int64) int {
	im.mu.Lock()
	ch := im.channels[channelID]
	im.mu.Unlock()
	if ch == nil {
		return 0
	}
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return len(ch.subs)
}

// IngestSub is one process's view of a channel ingest.
// R is the only read handle; Close only via IngestSub.Close (not R.Close alone
// for lifecycle — R.Close is safe but does not drop the refcount; always call Close).
type IngestSub struct {
	R io.ReadCloser

	pr *io.PipeReader
	pw *io.PipeWriter
	q  *subQueue

	ci *channelIngest

	closeOnce sync.Once
	closed    atomic.Bool

	// lastDropLog rate-limits the "transcoder behind" log (under channelIngest.mu).
	lastDropLog time.Time

	// drainedAt is when ingest dropped this stuck sub's backlog (zero: not
	// drained); writtenAtDrain is the bytes written to its pipe then. Under channelIngest.mu.
	drainedAt      time.Time
	writtenAtDrain uint64

	onForceClose atomic.Pointer[func()]
}

// OnForceClose registers f to run when ingest gives up on this subscriber
// (stuck transcoder, device lost, tuner taken). The owner uses it to stop a
// transcoder that might not exit on EOF.
func (s *IngestSub) OnForceClose(f func()) {
	s.onForceClose.Store(&f)
}

// FreshBytes is how many live source bytes have reached this subscriber's
// transcoder (Task 10's gate clock). The join snapshot, a reset head and
// PAT+PMT put back after an overflow are cached copies and don't count.
func (s *IngestSub) FreshBytes() uint64 { return s.q.freshBytes() }

// forceClose closes the sub on ingest's initiative and runs the owner's hook.
func (s *IngestSub) forceClose() {
	_ = s.Close()
	if f := s.onForceClose.Load(); f != nil {
		(*f)()
	}
}

// Close detaches this sub. Double-Close is safe. Last Close on a channel starts
// the 5s device-stream tail.
func (s *IngestSub) Close() error {
	s.closeOnce.Do(func() {
		s.closed.Store(true)
		// Closing the pipe reader unblocks any Write in drain and signals EOF to consumers.
		_ = s.pr.Close()
		if s.ci != nil {
			s.ci.removeSub(s)
		}
	})
	return nil
}

func (s *IngestSub) isClosed() bool {
	return s.closed.Load()
}

// pipeWriteSlice is how much drain hands FFmpeg's pipe at once (whole TS
// packets): every completed slice counts as progress, so a slow reader of
// a large join chunk is never mistaken for a stuck one. A reader slower
// than about one slice per 30s (~2 KiB/s, roughly 1000x slower than real
// time for broadcast TS) is treated as stuck; it cannot keep up anyway.
const pipeWriteSlice = 348 * tsPacketSize

func (s *IngestSub) drain(join []byte) {
	defer func() {
		_ = s.pw.Close()
	}()
	if len(join) > 0 {
		s.q.addInFlight(len(join))
		if !s.writeChunk(join, true) { // the join snapshot is a cached copy
			return
		}
	}
	for {
		chunk, cached, ok := s.q.popChunk()
		if !ok {
			return
		}
		if !s.writeChunk(chunk, cached) {
			return
		}
	}
}

// writeChunk writes chunk in slices, recording each as progress. After a
// reset (drain) it abandons the rest of the chunk at the next slice
// boundary, so the fresh headers follow at most one slice of old data.
// False when the pipe is closed.
func (s *IngestSub) writeChunk(chunk []byte, cached bool) bool {
	gen := s.q.resetGen()
	for off := 0; off < len(chunk); {
		if s.q.resetGen() != gen {
			s.q.abandon(len(chunk) - off)
			return true
		}
		end := off + pipeWriteSlice
		if end > len(chunk) {
			end = len(chunk)
		}
		n, err := s.pw.Write(chunk[off:end])
		if n > 0 {
			s.q.wroteFrom(n, cached)
		}
		if err != nil {
			return false
		}
		off = end
	}
	return true
}

// channelIngest is the per-channel single-flight device stream + fan-out.
type channelIngest struct {
	im        *IngestManager
	channelID int64

	mu sync.Mutex

	url     string
	body    io.ReadCloser
	running bool // pump goroutine active / device held (incl. tail)
	// active mirrors running for lock-free reads (isActive): attach holds mu
	// for the whole device dial, up to the dial timeout.
	active atomic.Bool

	subs map[*IngestSub]struct{}

	// join buffer state
	lastPAT []byte
	lastPMT []byte
	// videoPID and sourceHeight come from the PMT and the first MPEG-2
	// sequence header; sessions size their quality ladder from them.
	videoPID        uint16
	videoStreamType byte
	sourceHeight    int
	pmtPIDs         map[uint16]struct{}
	sinceJoin       []byte // since the join point: a complete key if joinValid, else the last PAT
	joinValid       bool   // sinceJoin starts at a complete video key
	pesOff          int    // offset in sinceJoin of the current video PES (-1: before the buffer)
	pesScan         []byte // its first keyScanBytes of elementary stream
	pesHdr          []byte // PES header bytes until pesHdrDone
	pesHdrDone      bool   // pesScan holds elementary stream, not header bytes
	pesDone         bool   // the current PES was classified
	pesPromoted     bool   // that classification moved the join to this PES
	videoCC         int    // last video payload continuity counter, -1 if none
	videoPay        []byte // that packet's payload, for one legal duplicate
	paramOff        int    // offset of the last PES with an H.264 SPS since the join (-1: none)
	ppsSeen         bool   // a PPS was seen at or after paramOff

	// onJoinSnapshot, if set, runs at the start of joinSnapshotLocked with
	// c.mu held (it must not acquire c.mu). Tests count stuck-rule snapshots.
	// Nil outside tests.
	onJoinSnapshot func()
	tsScrap        []byte // partial packet across chunk boundaries

	// tail: after last Close, keep device open this long
	tailCancel chan struct{}

	// released: ReleaseIdle closed this channel and removed it from the map;
	// attach must not dial on it again.
	released bool

	// pump control
	stopPump chan struct{}
	pumpDone chan struct{}
}

func newChannelIngest(im *IngestManager, channelID int64) *channelIngest {
	return &channelIngest{
		im:        im,
		channelID: channelID,
		subs:      make(map[*IngestSub]struct{}),
		pmtPIDs:   make(map[uint16]struct{}),
		pesOff:    -1,
		paramOff:  -1,
		videoCC:   -1,
	}
}

func (c *channelIngest) isActive() bool {
	return c.active.Load()
}

func (c *channelIngest) attach(ctx context.Context, url string) (*IngestSub, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.released {
		return nil, errIngestReleased
	}

	// Cancel any pending tail — re-Attach reuses the open device stream.
	c.cancelTailLocked()

	if c.running {
		c.url = url
		return c.addSubLocked(), nil
	}

	// The device stream may be shared by other sessions and must not die when
	// the request that started it returns.
	body, status, err := c.im.dial(context.WithoutCancel(ctx), url)
	if err == nil && (status < 200 || status > 299) && status != 0 {
		err = &DeviceError{Status: status}
	}
	if err != nil {
		if body != nil {
			_ = body.Close()
		}
		if errors.Is(err, ErrNoSignal) {
			c.im.noteReception(c.channelID, ReceptionNoSignal)
		}
		if status == http.StatusServiceUnavailable && !errors.Is(err, ErrNoSignal) && !errors.Is(err, ErrTunersBusy) {
			return nil, fmt.Errorf("ingest dial: %w (%v)", ErrTunersBusy, err)
		}
		return nil, fmt.Errorf("ingest dial: %w", err)
	}
	if body == nil {
		return nil, errors.New("ingest dial: nil body")
	}
	c.im.noteReception(c.channelID, ReceptionOK)

	c.url = url
	c.body = body
	c.running = true
	c.active.Store(true)
	c.stopPump = make(chan struct{})
	c.pumpDone = make(chan struct{})
	go c.pump()

	return c.addSubLocked(), nil
}

func (c *channelIngest) addSubLocked() *IngestSub {
	pr, pw := io.Pipe()
	sub := &IngestSub{
		R:  pr,
		pr: pr,
		pw: pw,
		q:  newSubQueue(ingestSubQueueMax, c.im.now),
		ci: c,
	}
	join := c.joinSnapshotLocked()
	c.subs[sub] = struct{}{}
	go sub.drain(join)
	return sub
}

func (c *channelIngest) joinSnapshotLocked() []byte {
	if c.onJoinSnapshot != nil {
		c.onJoinSnapshot()
	}
	n := len(c.lastPAT) + len(c.lastPMT) + len(c.sinceJoin)
	if n == 0 {
		return nil
	}
	out := make([]byte, 0, n)
	out = append(out, c.lastPAT...)
	out = append(out, c.lastPMT...)
	out = append(out, c.sinceJoin...)
	return out
}

func (c *channelIngest) removeSub(s *IngestSub) {
	c.mu.Lock()
	if _, ok := c.subs[s]; ok {
		delete(c.subs, s)
		// Wakes drain, which exits.
		s.q.close()
	}
	n := len(c.subs)
	running := c.running
	c.mu.Unlock()

	if n == 0 && running {
		c.startTail()
	}
}

func (c *channelIngest) startTail() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.subs) > 0 || !c.running {
		return
	}
	c.cancelTailLocked()
	cancel := make(chan struct{})
	c.tailCancel = cancel
	// Arm the timer before spawning so the tail starts now, not whenever the
	// goroutine is scheduled.
	expired := c.im.after(ingestTailDuration)
	go func() {
		select {
		case <-expired:
			c.mu.Lock()
			if len(c.subs) == 0 && c.running && c.tailCancel == cancel {
				c.teardownLocked()
				c.mu.Unlock()
				c.im.removeChannel(c.channelID, c)
				return
			}
			c.mu.Unlock()
		case <-cancel:
		}
	}()
}

func (c *channelIngest) cancelTailLocked() {
	if c.tailCancel != nil {
		close(c.tailCancel)
		c.tailCancel = nil
	}
}

// teardownLocked closes the device body and stops the pump. Caller holds c.mu.
func (c *channelIngest) teardownLocked() {
	c.cancelTailLocked()
	if c.stopPump != nil {
		select {
		case <-c.stopPump:
		default:
			close(c.stopPump)
		}
	}
	if c.body != nil {
		_ = c.body.Close()
		c.body = nil
	}
	c.running = false
	c.active.Store(false)
	// Wait for pump outside lock would deadlock if pump needs mu — pump exits
	// on body close / stopPump without needing to re-enter while we hold mu
	// only if we don't wait here. Callers that need pumpDone wait after unlock.
}

func (c *channelIngest) shutdown() {
	c.mu.Lock()
	subs := make([]*IngestSub, 0, len(c.subs))
	for s := range c.subs {
		subs = append(subs, s)
	}
	c.teardownLocked()
	// Drop subs under lock so removeSub sees them gone / ch already closed carefully
	for s := range c.subs {
		delete(c.subs, s)
		s.q.close()
	}
	c.mu.Unlock()

	for _, s := range subs {
		// Close reader; drain exits; do not call removeSub path again for refcount
		s.closeOnce.Do(func() {
			s.closed.Store(true)
			_ = s.pr.Close()
		})
	}
}

func (c *channelIngest) closeAllSubs(reason error) {
	_ = reason
	c.mu.Lock()
	subs := make([]*IngestSub, 0, len(c.subs))
	for s := range c.subs {
		subs = append(subs, s)
	}
	c.mu.Unlock()
	for _, s := range subs {
		s.forceClose()
	}
}

// watchIdle closes body once lastRead (UnixNano, updated by pump) is
// ingestIdleTimeout old. The returned stop func ends the watch.
func (c *channelIngest) watchIdle(body io.Closer, lastRead *atomic.Int64) (stop func()) {
	done := make(chan struct{})
	var once sync.Once
	wait := func() time.Duration {
		return ingestIdleTimeout - c.im.now().Sub(time.Unix(0, lastRead.Load()))
	}
	// Arm before spawning so a test's Advance can't race timer registration.
	timer := c.im.after(wait())
	go func() {
		for {
			select {
			case <-done:
				return
			case <-timer:
			}
			w := wait()
			if w <= 0 {
				log.Printf("ingest: channel %d: no data for %v, reconnecting", c.channelID, ingestIdleTimeout)
				_ = body.Close()
				return
			}
			timer = c.im.after(w)
		}
	}()
	return func() { once.Do(func() { close(done) }) }
}

func (c *channelIngest) pump() {
	defer close(c.pumpDone)

	buf := make([]byte, ingestChunkSize)
	var failStart time.Time
	backoff := ingestReconnectMin

	var lastRead atomic.Int64
	var watched io.ReadCloser
	var carry []byte // partial TS packet from the previous read
	stopWatch := func() {}
	defer func() { stopWatch() }()

	for {
		c.mu.Lock()
		body := c.body
		stop := c.stopPump
		running := c.running
		c.mu.Unlock()

		if !running || body == nil {
			return
		}
		if body != watched {
			carry = nil
			stopWatch()
			lastRead.Store(c.im.now().UnixNano())
			watched = body
			stopWatch = c.watchIdle(body, &lastRead)
		}

		n, err := body.Read(buf)
		if n > 0 {
			lastRead.Store(c.im.now().UnixNano())
		}

		// Check stop before processing (body.Close unblocks Read).
		select {
		case <-stop:
			return
		default:
		}

		if n > 0 {
			failStart = time.Time{}
			backoff = ingestReconnectMin
			var whole []byte
			whole, carry = alignTS(carry, buf[:n])
			if len(whole) > 0 {
				c.ingestChunk(whole)
			}
		}

		if err == nil {
			continue
		}

		// EOF or read error → reconnect path (unless stopped / no longer running).
		c.mu.Lock()
		if !c.running {
			c.mu.Unlock()
			return
		}
		// Close spent body
		if c.body != nil {
			_ = c.body.Close()
			c.body = nil
		}
		url := c.url
		stop = c.stopPump
		c.mu.Unlock()

		if failStart.IsZero() {
			failStart = c.im.now()
		}

		for {
			if c.im.now().Sub(failStart) >= ingestGiveUpAfter {
				c.closeAllSubs(err)
				c.mu.Lock()
				c.teardownLocked()
				c.mu.Unlock()
				c.im.removeChannel(c.channelID, c)
				return
			}

			select {
			case <-stop:
				return
			case <-c.im.after(backoff):
			}

			// Check again after wait (Attach tail teardown / shutdown).
			c.mu.Lock()
			if !c.running {
				c.mu.Unlock()
				return
			}
			stop = c.stopPump
			c.mu.Unlock()

			select {
			case <-stop:
				return
			default:
			}

			body, status, dialErr := c.im.dial(context.Background(), url)
			if status == http.StatusServiceUnavailable && !errors.Is(dialErr, ErrNoSignal) {
				if body != nil {
					_ = body.Close()
				}
				// 805 / header-less 503 on reconnect: the tuner was taken.
				c.closeAllSubs(ErrTunersBusy)
				c.mu.Lock()
				c.teardownLocked()
				c.mu.Unlock()
				c.im.removeChannel(c.channelID, c)
				return
			}
			if errors.Is(dialErr, ErrNoSignal) {
				c.im.noteReception(c.channelID, ReceptionNoSignal)
				log.Printf("ingest: channel %d: no signal on reconnect, retrying", c.channelID)
			}
			if dialErr == nil && body != nil {
				c.im.noteReception(c.channelID, ReceptionOK)
				c.mu.Lock()
				if !c.running {
					c.mu.Unlock()
					_ = body.Close()
					return
				}
				c.body = body
				// The new stream's PAT must not keep a pre-outage key.
				c.resetJoinOnReconnectLocked()
				c.mu.Unlock()
				// Resume outer read loop; reset failure window on successful dial.
				failStart = time.Time{}
				backoff = ingestReconnectMin
				break
			}
			if body != nil {
				_ = body.Close()
			}
			if backoff < ingestReconnectMax {
				backoff *= 2
				if backoff > ingestReconnectMax {
					backoff = ingestReconnectMax
				}
			}
			// No signal is waiting on the antenna, not a failing device: keep
			// retrying often so playback resumes soon after the signal returns.
			if errors.Is(dialErr, ErrNoSignal) && backoff > ingestNoSignalRetry {
				backoff = ingestNoSignalRetry
			}
		}
	}
}

func (c *channelIngest) ingestChunk(chunk []byte) {
	c.mu.Lock()
	c.updateJoinLocked(chunk)
	tables := c.tablesLocked()
	now := c.im.now()
	var stuck []*IngestSub
	for s := range c.subs {
		if s.isClosed() {
			continue
		}
		if n := s.q.push(chunk, tables); n > 0 && now.Sub(s.lastDropLog) >= 10*time.Second {
			s.lastDropLog = now
			log.Printf("ingest: channel %d: transcoder behind, dropped %d KiB of old data", c.channelID, n>>10)
		}
		if c.checkStuckLocked(s, now) {
			stuck = append(stuck, s)
		}
	}
	c.mu.Unlock()
	for _, s := range stuck {
		log.Printf("ingest: channel %d: transcoder stuck for %v, closing its input", c.channelID, ingestSubStuckTimeout+ingestSubKillGrace)
		s.forceClose()
	}
	c.im.noteChunk()
}

// setChunkAck installs the per-chunk test hook. Nil clears it.
func (m *IngestManager) setChunkAck(fn func()) {
	if fn == nil {
		m.chunkAck.Store(nil)
		return
	}
	f := fn
	m.chunkAck.Store(&f)
}

// noteChunk runs the test hook, if any, after a device chunk is fanned out.
func (m *IngestManager) noteChunk() {
	if p := m.chunkAck.Load(); p != nil && *p != nil {
		(*p)()
	}
}

// checkStuckLocked applies the stuck rule to one sub and reports whether its
// input must be closed. A transcoder that takes no bytes for
// ingestSubStuckTimeout is drained first: its backlog is replaced by PAT,
// PMT and the stream since the join point, as after an overflow. It is
// closed only if no byte reaches it for ingestSubKillGrace after that; one
// that reads again was just slow and is left alone.
func (c *channelIngest) checkStuckLocked(s *IngestSub, now time.Time) bool {
	if !s.drainedAt.IsZero() {
		if s.q.writtenBytes() != s.writtenAtDrain {
			log.Printf("ingest: channel %d: transcoder reading again %v after its backlog was dropped",
				c.channelID, now.Sub(s.drainedAt).Round(time.Second))
			s.drainedAt = time.Time{}
			return false
		}
		return now.Sub(s.drainedAt) >= ingestSubKillGrace
	}
	// Cheap guard: the join snapshot copies up to 4 MiB under c.mu, so it is
	// built only after this reader has already been idle. beginDrain
	// re-checks under the queue lock; a write in between does not drain.
	if s.q.idleFor(now) < ingestSubStuckTimeout {
		return false
	}
	dropped, baseline, idle, drained := s.q.beginDrain(now, ingestSubStuckTimeout, c.joinSnapshotLocked())
	if !drained {
		return false
	}
	s.drainedAt, s.writtenAtDrain = now, baseline
	log.Printf("ingest: channel %d: transcoder read nothing for %v; dropped its %d KiB backlog and resent the stream headers",
		c.channelID, idle.Round(time.Second), dropped>>10)
	return false
}

// tablesLocked returns a fresh copy of the current PAT+PMT (nil if unknown).
func (c *channelIngest) tablesLocked() []byte {
	if len(c.lastPAT)+len(c.lastPMT) == 0 {
		return nil
	}
	out := make([]byte, 0, len(c.lastPAT)+len(c.lastPMT))
	out = append(out, c.lastPAT...)
	return append(out, c.lastPMT...)
}

func (c *channelIngest) updateJoinLocked(chunk []byte) {
	c.tsScrap = append(c.tsScrap, chunk...)
	for {
		// Resync to 0x47
		for len(c.tsScrap) > 0 && c.tsScrap[0] != tsSyncByte {
			c.tsScrap = c.tsScrap[1:]
		}
		if len(c.tsScrap) < tsPacketSize {
			return
		}
		pkt := c.tsScrap[:tsPacketSize]
		c.tsScrap = c.tsScrap[tsPacketSize:]
		// Defensive copy — scrap may be resliced later
		p := make([]byte, tsPacketSize)
		copy(p, pkt)
		c.handleTSPacketLocked(p)
	}
}

func (c *channelIngest) handleTSPacketLocked(pkt []byte) {
	pid := tsPID(pkt)
	switch {
	case pid == tsPIDPAT:
		c.lastPAT = pkt
		c.pmtPIDs = parsePATPMTPIDs(pkt)
		if !c.joinValid {
			c.restartJoinOnPATLocked()
		}
		c.capJoinLocked()
	case c.isPMTPID(pid):
		c.lastPMT = pkt
		info := parsePMT(pkt)
		if info.VideoPID != c.videoPID || info.VideoStreamType != c.videoStreamType {
			c.videoPID, c.videoStreamType = info.VideoPID, info.VideoStreamType
			// Old PID's parameter sets and open PES must not validate the new one.
			c.restartJoinLocked()
		}
		// Tables are served from lastPAT/lastPMT; do not duplicate into sinceJoin.
		c.capJoinLocked()
	default:
		if c.videoPID != 0 && pid == c.videoPID {
			if c.sourceHeight == 0 {
				// A header split across packets only delays detection.
				c.sourceHeight = sequenceHeaderHeight(pkt[4:])
			}
			c.videoPacketLocked(pkt)
		} else {
			c.sinceJoin = append(c.sinceJoin, pkt...)
		}
		c.capJoinLocked()
	}
}

// restartJoinOnPATLocked restarts the since-PAT buffer. A PAT that arrives
// while a candidate PES is still unclassified keeps that PES and, when an
// earlier PES holds its parameter sets, keeps from there too.
func (c *channelIngest) restartJoinOnPATLocked() {
	if !c.pesDone && c.pesOff >= 0 {
		off := c.pesOff
		if c.paramOff >= 0 && c.paramOff < off {
			off = c.paramOff
		}
		if off > 0 {
			c.sinceJoin = c.sinceJoin[off:]
			c.pesOff -= off
			if c.paramOff >= 0 {
				c.paramOff -= off
			}
		}
		c.joinValid = false
		return
	}
	c.restartJoinLocked()
}

// restartJoinLocked empties the buffer (today's join: since the last PAT).
func (c *channelIngest) restartJoinLocked() {
	c.sinceJoin = c.sinceJoin[:0]
	c.pesOff, c.paramOff, c.ppsSeen = -1, -1, false
	// Keep the backing arrays. A nil slice would be reallocated on the next scan.
	c.pesScan, c.pesHdr = c.pesScan[:0], c.pesHdr[:0]
	c.pesHdrDone, c.pesDone, c.pesPromoted = false, false, false
	c.videoCC, c.videoPay = -1, nil
	c.joinValid = false
}

// resetJoinOnReconnectLocked drops a pre-outage key and any partial packet
// so the new stream's first PAT starts a fresh since-PAT join.
func (c *channelIngest) resetJoinOnReconnectLocked() {
	c.restartJoinLocked()
	c.tsScrap = nil
}

// keyCodec reports whether joins can start at a video key for this stream.
func (c *channelIngest) keyCodec() bool {
	switch c.videoStreamType {
	case 0x01, 0x02, 0x1B:
		return true
	}
	return false
}

// videoPacketLocked appends a video packet, scanning each PES (across TS
// packets) for a key; a complete key moves the join point to it.
func (c *channelIngest) videoPacketLocked(pkt []byte) {
	if !c.keyCodec() {
		c.sinceJoin = append(c.sinceJoin, pkt...)
		return
	}
	afc := (pkt[3] >> 4) & 0x3
	if afc == 0 || afc == 2 { // no payload: the continuity counter does not increment
		if tsDiscontinuity(pkt) && pkt[1]&0x40 == 0 {
			c.damagePESLocked()
		}
		c.sinceJoin = append(c.sinceJoin, pkt...)
		return
	}
	payload := tsPayload(pkt)
	cc := int(pkt[3] & 0x0F)
	tei := pkt[1]&0x80 != 0
	disc := tsDiscontinuity(pkt)
	// One identical copy is legal only when the packet is clean. TEI and a
	// discontinuity are damage even if the payload repeats.
	if !tei && !disc && c.videoCC >= 0 && cc == c.videoCC && bytes.Equal(payload, c.videoPay) {
		return
	}
	pusi := pkt[1]&0x40 != 0
	loss := tei // transport_error_indicator: do not scan
	if c.videoCC >= 0 && cc != (c.videoCC+1)&0x0F && !disc {
		loss = true // missing packet: don't splice the two sides together
	}
	if disc && !pusi {
		loss = true // discontinuity mid-PES
	}
	c.videoCC = cc
	c.videoPay = append(c.videoPay[:0], payload...)
	switch {
	case pusi && tei:
		c.damagePESLocked()
		c.pesOff, c.pesDone = -1, true
	case pusi && disc:
		// Splice: the previous PES did not finish, so do not classify it.
		if !c.pesDone {
			c.abandonCandidateLocked()
		}
		c.startPESLocked(payload)
	case pusi && loss:
		c.damagePESLocked()
		c.startPESLocked(payload)
	case pusi:
		c.classifyPESLocked()
		c.startPESLocked(payload)
	case loss:
		c.damagePESLocked()
	default:
		c.scanPESLocked(payload)
	}
	c.sinceJoin = append(c.sinceJoin, pkt...)
	if !c.pesDone && len(c.pesScan) >= keyScanBytes {
		c.classifyPESLocked()
	}
}

// startPESLocked begins a candidate PES at the packet about to be appended.
func (c *channelIngest) startPESLocked(payload []byte) {
	c.pesOff, c.pesDone, c.pesPromoted = len(c.sinceJoin), false, false
	c.pesHdrDone = false
	c.pesHdr = append(c.pesHdr[:0], payload...)
	c.pesScan = c.pesScan[:0]
	c.finishPESHeaderLocked()
}

// scanPESLocked appends elementary stream from a continuation packet.
func (c *channelIngest) scanPESLocked(payload []byte) {
	if c.pesDone || c.pesOff < 0 || len(c.pesScan) >= keyScanBytes {
		return
	}
	if c.pesHdrDone {
		c.pesScan = append(c.pesScan, payload...)
		return
	}
	c.pesHdr = append(c.pesHdr, payload...)
	c.finishPESHeaderLocked()
}

// damagePESLocked drops loss inside the current video PES. Only the PES that
// established the join is invalidated. Damage to any other PES, including one
// classified early at the scan cap, leaves the previous key in place.
func (c *channelIngest) damagePESLocked() {
	if c.pesPromoted {
		cc := c.videoCC
		pay := append([]byte(nil), c.videoPay...)
		c.restartJoinLocked()
		c.videoCC = cc
		c.videoPay = pay
		return
	}
	c.abandonCandidateLocked()
}

// abandonCandidateLocked drops the open PES. It is not classified, and the
// previous complete key stays the join point.
func (c *channelIngest) abandonCandidateLocked() {
	if c.pesDone || c.pesOff < 0 {
		return
	}
	c.pesDone = true
	c.pesOff = -1
	c.pesPromoted = false
	c.pesScan = c.pesScan[:0]
	c.pesHdr = c.pesHdr[:0]
	c.pesHdrDone = false
}

// finishPESHeaderLocked moves elementary-stream bytes out of an assembled
// PES header into the scan buffer. A header split across packets stays out
// of the scan until it is complete.
func (c *channelIngest) finishPESHeaderLocked() {
	if _, ok := pesHeaderLen(c.pesHdr); !ok {
		return
	}
	c.pesHdrDone = true
	if es := pesPayload(c.pesHdr); len(es) > 0 {
		c.pesScan = append(c.pesScan, es...)
	}
}

// classifyPESLocked looks at the current PES once and moves the join point
// when it completes a key.
func (c *channelIngest) classifyPESLocked() {
	if c.pesDone || c.pesOff < 0 || !c.keyCodec() {
		c.pesDone = true
		return
	}
	c.pesDone = true
	f := scanVideoKey(c.pesScan, c.videoStreamType)
	switch c.videoStreamType {
	case 0x01, 0x02:
		if f.seq {
			c.joinAtLocked(c.pesOff)
		}
	case 0x1B:
		if f.sps {
			c.paramOff, c.ppsSeen = c.pesOff, f.pps
		} else if f.pps && c.paramOff >= 0 {
			c.ppsSeen = true
		}
		switch {
		case f.idr && f.sps && f.pps:
			c.joinAtLocked(c.pesOff)
		case f.idr && c.paramOff >= 0 && c.ppsSeen:
			c.joinAtLocked(c.paramOff) // keep the parameter sets ahead of the IDR
		}
		// An IDR without parameter sets is not a decodable join: keep the old one.
	}
}

// joinAtLocked makes sinceJoin start at off (a complete key).
func (c *channelIngest) joinAtLocked(off int) {
	c.sinceJoin = append(c.sinceJoin[:0], c.sinceJoin[off:]...)
	c.pesOff -= off
	if c.paramOff >= off {
		c.paramOff -= off
	} else {
		c.paramOff, c.ppsSeen = -1, false
	}
	c.joinValid = true
	c.pesPromoted = true
}

func (c *channelIngest) isPMTPID(pid uint16) bool {
	_, ok := c.pmtPIDs[pid]
	return ok
}

func (c *channelIngest) capJoinLocked() {
	trimmed := 0
	for len(c.lastPAT)+len(c.lastPMT)+len(c.sinceJoin)-trimmed > ingestJoinBufMax && len(c.sinceJoin)-trimmed >= tsPacketSize {
		trimmed += tsPacketSize
	}
	if trimmed == 0 {
		return
	}
	// Reslice. Compacting with append copies the whole buffer on every packet
	// once the cap is reached, which stalls the ingest pump.
	c.sinceJoin = c.sinceJoin[trimmed:]
	// The key at the head is gone: not a decodable join any more.
	c.joinValid = false
	c.pesPromoted = false
	c.pesOff -= trimmed
	if c.pesOff < 0 {
		c.pesOff, c.pesDone = -1, true
	}
	c.paramOff -= trimmed
	if c.paramOff < 0 {
		c.paramOff, c.ppsSeen = -1, false
	}
}

// tsDiscontinuity reports the adaptation-field discontinuity_indicator.
func tsDiscontinuity(pkt []byte) bool {
	afc := (pkt[3] >> 4) & 0x3
	if (afc != 2 && afc != 3) || len(pkt) < 6 || pkt[4] == 0 {
		return false
	}
	return pkt[5]&0x80 != 0
}

// tsPayload is the packet's payload after any adaptation field (nil if none).
func tsPayload(pkt []byte) []byte {
	if len(pkt) < tsPacketSize {
		return nil
	}
	off := 4
	switch (pkt[3] >> 4) & 0x3 {
	case 0, 2:
		return nil
	case 3:
		off += 1 + int(pkt[4])
	}
	if off >= len(pkt) {
		return nil
	}
	return pkt[off:]
}

// pesHeaderLen is the size of a PES header: 6 bytes + 3 + PES_header_data_length.
// ok is false when the header is split and more bytes are needed. A buffer
// that is not a PES start is elementary stream (0, true).
func pesHeaderLen(b []byte) (int, bool) {
	if len(b) >= 3 && (b[0] != 0 || b[1] != 0 || b[2] != 1) {
		return 0, true
	}
	if len(b) < 9 {
		return 0, false
	}
	n := 9 + int(b[8])
	if len(b) < n {
		return 0, false
	}
	return n, true
}

// pesPayload strips a PES header. An incomplete header yields nil so header
// bytes are never scanned as elementary stream.
func pesPayload(p []byte) []byte {
	n, ok := pesHeaderLen(p)
	if !ok || n > len(p) {
		return nil
	}
	return p[n:]
}

// nalFlags is what scanVideoKey found in a PES's first bytes.
type nalFlags struct{ seq, sps, pps, idr bool }

// scanVideoKey finds an MPEG-2 sequence header (stream types 0x01/0x02) or
// H.264 SPS, PPS and IDR NAL units (0x1B). Other codecs report nothing.
func scanVideoKey(b []byte, streamType byte) nalFlags {
	var f nalFlags
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		code := b[i+3]
		switch streamType {
		case 0x01, 0x02:
			if code == 0xB3 {
				f.seq = true
			}
		case 0x1B:
			if code&0x80 != 0 { // forbidden_zero_bit: not a NAL header
				break
			}
			switch code & 0x1F {
			case 7:
				f.sps = true
			case 8:
				f.pps = true
			case 5:
				f.idr = true
			}
		}
	}
	return f
}

func tsPID(pkt []byte) uint16 {
	if len(pkt) < 3 {
		return 0x1FFF
	}
	return uint16(pkt[1]&0x1F)<<8 | uint16(pkt[2])
}

// parsePATPMTPIDs extracts program_map_PIDs from a PAT TS packet (minimal PSI).
func parsePATPMTPIDs(pkt []byte) map[uint16]struct{} {
	out := make(map[uint16]struct{})
	if len(pkt) < tsPacketSize || pkt[0] != tsSyncByte {
		return out
	}
	pusi := pkt[1]&0x40 != 0
	afc := (pkt[3] >> 4) & 0x3
	i := 4
	if afc == 2 || afc == 3 { // adaptation field present
		if i >= len(pkt) {
			return out
		}
		afLen := int(pkt[i])
		i++
		i += afLen
	}
	if i >= len(pkt) {
		return out
	}
	if pusi {
		ptr := int(pkt[i])
		i++
		i += ptr
	}
	// section: table_id(1) + section_length(12 bits in 2 bytes) ...
	if i+8 > len(pkt) {
		return out
	}
	if pkt[i] != 0x00 { // PAT table_id
		return out
	}
	sectionLen := int(pkt[i+1]&0x0F)<<8 | int(pkt[i+2])
	// section starts at table_id; programs begin after 8-byte header:
	// table_id(1)+section_len(2)+ts_id(2)+ver(1)+sec_num(1)+last_sec(1) = 8
	progStart := i + 8
	// end of programs = section start + 3 + section_length - 4 (CRC)
	sectionStart := i
	end := sectionStart + 3 + sectionLen - 4
	if end > len(pkt) {
		end = len(pkt)
	}
	for p := progStart; p+4 <= end; p += 4 {
		progNum := int(pkt[p])<<8 | int(pkt[p+1])
		pid := uint16(pkt[p+2]&0x1F)<<8 | uint16(pkt[p+3])
		if progNum != 0 {
			out[pid] = struct{}{}
		}
	}
	return out
}

// ProgramInfo waits up to timeout for the channel's PMT and source height.
// ok is false when no PMT arrived (callers assume one unnamed audio track).
// SourceHeight may still be 0 (H.264 or not seen yet) when ok is true.
func (m *IngestManager) ProgramInfo(channelID int64, timeout time.Duration) (ProgramInfo, bool) {
	deadline := time.Now().Add(timeout)
	for {
		m.mu.Lock()
		c := m.channels[channelID]
		m.mu.Unlock()
		if c != nil {
			c.mu.Lock()
			pmt, h := c.lastPMT, c.sourceHeight
			c.mu.Unlock()
			if pmt != nil {
				info := parsePMT(pmt)
				// Only MPEG-2 carries the height we read; don't wait for it
				// on H.264 or other video.
				if h > 0 || !info.VideoMPEG2 || !time.Now().Before(deadline) {
					info.SourceHeight = h
					return info, true
				}
			}
		}
		if !time.Now().Before(deadline) {
			return ProgramInfo{}, false
		}
		time.Sleep(20 * time.Millisecond)
	}
}
