package noteformat

import (
	"container/list"
	"strconv"
	"sync"
)

// A projection is a pure function of the authored source, so reads that
// re-project unchanged files reuse one validated result. Callers always get a
// Copy, so no caller can mutate the shared entry. The LRU is bounded by both
// entry count and an estimated retained-byte budget so long-lived `rzm serve`
// processes cannot accumulate unbounded resident heap.
const (
	projectionMemoEntries  = 4096
	projectionMemoMaxBytes = 32 << 20 // 32 MiB estimated retained heap budget
)

type projectionMemoEntry struct {
	key        string
	bytes      int
	projection Projection
}

type projectionMemo struct {
	mu       sync.Mutex
	max      int
	maxBytes int
	bytes    int
	order    *list.List
	entries  map[string]*list.Element
}

func newProjectionMemo(max int) *projectionMemo {
	return newProjectionMemoWithByteBudget(max, projectionMemoMaxBytes)
}

func newProjectionMemoWithByteBudget(max int, maxBytes int) *projectionMemo {
	return &projectionMemo{
		max:      max,
		maxBytes: maxBytes,
		order:    list.New(),
		entries:  make(map[string]*list.Element),
	}
}

func estimateProjectionBytes(key string, projection Projection) int {
	size := 512 + len(key) + len(projection.ProviderVersion) + len(projection.ProjectionVersion)
	for _, diag := range projection.Diagnostics {
		size += 128 + len(diag.Code) + len(diag.Message)
	}
	facts := projection.Facts
	if facts.Structure != nil {
		size += 128
		for i := range facts.Structure.Owners {
			o := &facts.Structure.Owners[i]
			size += 256 + len(o.Collection) + len(o.Address)
			size += len(o.OwnRanges) * 16
			size += len(o.Properties) * 128
			size += len(o.Locators) * 64
			if o.Title != nil {
				size += 64 + len(o.Title.Value)
			}
			if o.DisplayTitle != nil {
				size += 64 + len(o.DisplayTitle.Value)
			}
			if o.Markdown != nil {
				size += 192 + len(o.Markdown.SourceID) + len(o.Markdown.Markers)*64
			}
		}
		for i := range facts.Structure.Values {
			v := &facts.Structure.Values[i]
			size += 128 + len(v.Items)*8 + len(v.Entries)*64
			if v.Scalar != nil {
				size += 64 + len(v.Scalar.stringVal) + len(v.Scalar.number)
			}
		}
	}
	size += len(facts.RootMetadata) * 160
	for i := range facts.InlineProperties {
		size += 96 + len(facts.InlineProperties[i].Key) + len(facts.InlineProperties[i].Value)
	}
	size += len(facts.Tags) * 64
	size += len(facts.Aliases) * 64
	for i := range facts.Links {
		link := &facts.Links[i]
		size += 192 + len(link.ResolverInput) + len(link.Target) + len(link.Path) + len(link.Fragment) + len(link.Display)
	}
	size += len(facts.RelativeLinkDefinitions) * 64
	size += len(facts.FragmentTargets) * 96
	for i := range facts.SearchRegions {
		size += 128 + len(facts.SearchRegions[i].Text)
	}
	return size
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
	entryBytes := estimateProjectionBytes(key, projection)
	if m.maxBytes > 0 && entryBytes > m.maxBytes {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if elem, ok := m.entries[key]; ok {
		prev := elem.Value.(projectionMemoEntry)
		m.bytes -= prev.bytes
		elem.Value = projectionMemoEntry{key: key, bytes: entryBytes, projection: projection}
		m.bytes += entryBytes
		m.order.MoveToFront(elem)
	} else {
		elem := m.order.PushFront(projectionMemoEntry{key: key, bytes: entryBytes, projection: projection})
		m.entries[key] = elem
		m.bytes += entryBytes
	}
	for (m.max > 0 && m.order.Len() > m.max) || (m.maxBytes > 0 && m.bytes > m.maxBytes) {
		back := m.order.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(projectionMemoEntry)
		delete(m.entries, evicted.key)
		m.order.Remove(back)
		m.bytes -= evicted.bytes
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
