package algorithms

import "sort"

// WeakComponents returns sorted members of each weakly connected component.
// Callers that assign stable IDs must order the components first.
func WeakComponents(adjacency map[string]map[string]struct{}) [][]string {
	neighbors := make(map[string][]string, len(adjacency))
	for node := range adjacency {
		neighbors[node] = nil
	}
	for src, targets := range adjacency {
		for dst := range targets {
			neighbors[src] = append(neighbors[src], dst)
			neighbors[dst] = append(neighbors[dst], src)
		}
	}

	var components [][]string
	visited := make(map[string]bool, len(neighbors))
	for node := range neighbors {
		if visited[node] {
			continue
		}
		visited[node] = true
		members := []string{node}
		for i := 0; i < len(members); i++ {
			for _, next := range neighbors[members[i]] {
				if !visited[next] {
					visited[next] = true
					members = append(members, next)
				}
			}
		}
		sort.Strings(members)
		components = append(components, members)
	}
	return components
}
