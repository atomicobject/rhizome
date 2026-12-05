package noteformat

import (
	"container/list"
	"strconv"
	"sync"
)

// A projection is a pure function of the authored source, so reads that
// re-project unchanged files reuse one validated result. Callers always get a
// Copy, so no caller can mutate the shared entry.
const projectionMemoEntries = 4096

type projectionMemoEntry struct {
	key        string
	projection Projection
}

type projectionMemo struct {
	mu      sync.Mutex
	max     int
	order   *list.List
	entries map[string]*list.Element
}

func newProjectionMemo(max int) *projectionMemo {
	return &projectionMemo{
		max:     max,
		order:   list.New(),
		entries: make(map[string]*list.Element),
	}
}

func projectionMemoKey(format FormatID, source AuthoredSource) string {
	return string(format) + "\x00" + source.Path().String() + "\x00" + source.ContentHash() + "\x00" + strconv.FormatInt(source.mtime, 10)
}

func (m *projectionMemo) get(key string) (Projection, bool) {
	if m == nil {
		return Projection{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	elem, ok := m.entries[key]
	if !ok {
		return Projection{}, false
	}
	m.order.MoveToFront(elem)
	return elem.Value.(projectionMemoEntry).projection, true
}

func (m *projectionMemo) put(key string, projection Projection) {
	if m == nil || m.max <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if elem, ok := m.entries[key]; ok {
		elem.Value = projectionMemoEntry{key: key, projection: projection}
		m.order.MoveToFront(elem)
		return
	}
	elem := m.order.PushFront(projectionMemoEntry{key: key, projection: projection})
	m.entries[key] = elem
	for m.order.Len() > m.max {
		back := m.order.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(projectionMemoEntry)
		delete(m.entries, evicted.key)
		m.order.Remove(back)
	}
}

// ProjectCached is Project for read paths that re-project unchanged files on
// every request. Indexing keeps calling Project so it always runs the projector.
func (r Runtime) ProjectCached(source AuthoredSource) (Projection, error) {
	descriptor, err := r.descriptorForSource(source)
	if err != nil {
		return Projection{}, err
	}
	key := projectionMemoKey(descriptor.ID, source)
	if cached, ok := r.projections.get(key); ok {
		return cached.Copy(), nil
	}
	projection, err := r.Project(source)
	if err != nil {
		return Projection{}, err
	}
	r.projections.put(key, projection.Copy())
	return projection, nil
}
