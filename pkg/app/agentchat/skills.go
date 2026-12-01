package agentchat

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/loginpath"
)

const (
	skillsCacheTTL      = 60 * time.Second
	skillsErrorCacheTTL = 5 * time.Second
	skillsProbeTimeout  = 10 * time.Second
)

type SkillsResponse struct {
	Harness harness.Kind    `json:"harness"`
	Skills  []harness.Skill `json:"skills"`
	Error   string          `json:"error,omitempty"`
}

type skillsCacheEntry struct {
	skills    []harness.Skill
	err       string
	checkedAt time.Time
}

type skillsCall struct {
	done       chan struct{}
	generation uint64
	response   SkillsResponse
}

// Skills returns the skills available to kind in the service's vault, cached
// per harness. An empty kind resolves to the currently active harness.
func (s *Service) Skills(ctx context.Context, kind harness.Kind) (SkillsResponse, error) {
	kind = harness.Kind(strings.ToLower(strings.TrimSpace(string(kind))))
	if kind == "" {
		settings, err := s.Settings(ctx)
		if err != nil {
			return SkillsResponse{}, err
		}
		kind = settings.Resolved.Harness
		if kind == "" {
			return SkillsResponse{Skills: []harness.Skill{}}, nil
		}
	}
	driver := s.harnesses[kind]
	if driver == nil {
		return SkillsResponse{}, fmt.Errorf("harness %q is unavailable", kind)
	}
	lister, ok := driver.(harness.SkillLister)
	if !ok {
		return SkillsResponse{Harness: kind, Skills: []harness.Skill{}}, nil
	}

	now := time.Now()
	s.mu.Lock()
	if cached, ok := s.skills[kind]; ok && now.Sub(cached.checkedAt) < skillsTTL(cached.err) {
		resp := SkillsResponse{
			Harness: kind,
			Skills:  append([]harness.Skill{}, cached.skills...),
			Error:   cached.err,
		}
		s.mu.Unlock()
		return resp, nil
	}
	generation := s.skillsGeneration
	if existing, ok := s.skillsInFlight[kind]; ok && existing.generation == generation {
		s.mu.Unlock()
		select {
		case <-existing.done:
			return cloneSkillsResponse(existing.response), nil
		case <-ctx.Done():
			return SkillsResponse{}, ctx.Err()
		}
	}
	call := &skillsCall{done: make(chan struct{}), generation: generation}
	s.skillsInFlight[kind] = call
	vaultPath := s.vaultPath
	s.mu.Unlock()

	resp := probeSkills(s.ctx, kind, lister, vaultPath)
	checkedAt := time.Now()

	s.mu.Lock()
	call.response = resp
	if s.skillsInFlight[kind] == call {
		delete(s.skillsInFlight, kind)
	}
	if s.skillsGeneration == generation {
		s.skills[kind] = skillsCacheEntry{
			skills:    append([]harness.Skill{}, resp.Skills...),
			err:       resp.Error,
			checkedAt: checkedAt,
		}
	}
	close(call.done)
	s.mu.Unlock()

	return cloneSkillsResponse(resp), nil
}

func probeSkills(ctx context.Context, kind harness.Kind, lister harness.SkillLister, dir string) SkillsResponse {
	loginpath.Path()
	probeCtx, cancel := context.WithTimeout(ctx, skillsProbeTimeout)
	defer cancel()
	skills, err := lister.ListSkills(probeCtx, dir)
	if err != nil {
		return SkillsResponse{Harness: kind, Skills: []harness.Skill{}, Error: err.Error()}
	}
	if skills == nil {
		skills = []harness.Skill{}
	}
	return SkillsResponse{Harness: kind, Skills: harness.NormalizeSkills(skills)}
}

func skillsTTL(errText string) time.Duration {
	if errText != "" {
		return skillsErrorCacheTTL
	}
	return skillsCacheTTL
}

func cloneSkillsResponse(resp SkillsResponse) SkillsResponse {
	resp.Skills = append([]harness.Skill{}, resp.Skills...)
	return resp
}
