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
		size += 128 + len(facts.Structure.Root)
		for i := range facts.Structure.Owners {
			o := &facts.Structure.Owners[i]
			size += 256 + len(o.Key) + len(o.Parent) + len(o.Collection) + len(o.Address)
			size += len(o.OwnRanges) * 16
			for j := range o.Properties {
				size += 128 + len(o.Properties[j].Key) + len(o.Properties[j].Source)
			}
			for j := range o.Locators {
				size += 64 + len(o.Locators[j].Value)
			}
			if o.Title != nil {
				size += 64 + len(o.Title.Value)
			}
			if o.DisplayTitle != nil {
				size += 64 + len(o.DisplayTitle.Value)
			}
			if o.Markdown != nil {
				size += 192 + len(o.Markdown.SourceID) + len(o.Markdown.MalformedBlockID) + len(o.Markdown.RepeatedBlockID)
				for j := range o.Markdown.Markers {
					size += 64 + len(o.Markdown.Markers[j].Value)
				}
				if o.Markdown.ItemTitle != nil {
					size += 64 + len(o.Markdown.ItemTitle.Value)
				}
				if o.Markdown.ItemSummary != nil {
					size += 64 + len(o.Markdown.ItemSummary.Value)
				}
				if o.Markdown.ItemDetail != nil {
					size += 64 + len(o.Markdown.ItemDetail.Value)
				}
			}
		}
		for i := range facts.Structure.Values {
			v := &facts.Structure.Values[i]
			size += 128 + len(v.Items)*8
			for j := range v.Entries {
				size += 64 + estimateMetadataValueBytes(v.Entries[j].Key)
			}
			if v.Scalar != nil {
				size += 64 + estimateMetadataValueBytes(*v.Scalar)
			}
		}
	}
	if facts.DocumentBase != nil {
		size += 64 + estimateURIReferenceBytes(&facts.DocumentBase.URI)
	}
	if facts.Title != nil {
		size += 64 + len(facts.Title.Value)
	}
	for i := range facts.RootMetadata {
		size += 160 + len(facts.RootMetadata[i].Key) + estimateMetadataValueBytes(facts.RootMetadata[i].Value)
	}
	for i := range facts.InlineProperties {
		size += 96 + len(facts.InlineProperties[i].Key) + len(facts.InlineProperties[i].Value)
	}
	for i := range facts.Tags {
		size += 64 + len(facts.Tags[i].Value)
	}
	for i := range facts.Aliases {
		size += 64 + len(facts.Aliases[i].Value)
	}
	for i := range facts.Links {
		link := &facts.Links[i]
		size += 192 + len(link.ResolverInput) + len(link.Target) + len(link.Path) + len(link.Fragment) + len(link.Display)
		if link.URI != nil {
			size += estimateURIReferenceBytes(link.URI)
		}
	}
	for i := range facts.RelativeLinkDefinitions {
		size += 64 + len(facts.RelativeLinkDefinitions[i])
	}
	for i := range facts.FragmentTargets {
		size += 96 + len(facts.FragmentTargets[i].Text) + len(facts.FragmentTargets[i].NormalizedText)
	}
	for i := range facts.SearchRegions {
		size += 128 + len(facts.SearchRegions[i].Text) + len(facts.SearchRegions[i].MediaType)
	}
	return size
}

func estimateURIReferenceBytes(u *URIReferenceFact) int {
	if u == nil {
		return 0
	}
	return 128 + len(u.Raw) + len(u.Scheme) + len(u.Authority) + len(u.Path) + len(u.Query) + len(u.Fragment)
}

func estimateMetadataValueBytes(v MetadataValue) int {
	size := len(v.stringVal) + len(v.number)
	for i := range v.array {
		size += 48 + estimateMetadataValueBytes(v.array[i])
	}
	for i := range v.object {
		size += 64 + len(v.object[i].Key) + estimateMetadataValueBytes(v.object[i].Value)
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
