package readerwire

const ActionBrowse = "browse"
const BrowsePageSize = 100

type BrowsePage struct {
	Results []BrowseNote `json:"results"`
	Next    int          `json:"next"`
}

type BrowseNote struct {
	Handle     string   `json:"handle"`
	Path       string   `json:"path"`
	Title      string   `json:"title"`
	Collection string   `json:"collection"`
	Links      []string `json:"links"`
	Aliases    []string `json:"aliases,omitempty"`
}
