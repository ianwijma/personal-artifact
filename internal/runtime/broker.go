package runtime

import "sync"

// MaxStreams is the cap on open live-update streams.
const MaxStreams = 200

// Broker fans out "page P now has version N" events to open SSE streams.
// In-memory; the server runs a single replica.
type Broker struct {
	mu   sync.Mutex
	subs map[int64]map[chan int64]struct{}
	n    int
}

// NewBroker returns an empty broker.
func NewBroker() *Broker {
	return &Broker{subs: map[int64]map[chan int64]struct{}{}}
}

// Subscribe registers a stream for a page. ok is false when MaxStreams streams
// are already open. Call cancel when the stream ends.
func (b *Broker) Subscribe(pageID int64) (events <-chan int64, cancel func(), ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.n >= MaxStreams {
		return nil, nil, false
	}
	ch := make(chan int64, 8)
	if b.subs[pageID] == nil {
		b.subs[pageID] = map[chan int64]struct{}{}
	}
	b.subs[pageID][ch] = struct{}{}
	b.n++
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if _, ok := b.subs[pageID][ch]; ok {
			delete(b.subs[pageID], ch)
			if len(b.subs[pageID]) == 0 {
				delete(b.subs, pageID)
			}
			b.n--
		}
	}, true
}

// Emit tells every stream of the page about a new version. Slow streams drop
// the event instead of blocking the publisher.
func (b *Broker) Emit(pageID, version int64) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs[pageID] {
		select {
		case ch <- version:
		default:
		}
	}
}

// Streams is the number of open streams.
func (b *Broker) Streams() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.n
}
