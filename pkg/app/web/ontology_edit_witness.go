package web

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
)

// OntologyEditWitness identifies one accepted revision, including its source evidence.
type OntologyEditWitness string

// UnmarshalJSON treats only omission as opting out; an explicit null or empty string must not disable the guard.
func (w *OntologyEditWitness) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("edit session witness must not be empty")
	}
	*w = OntologyEditWitness(value)
	return nil
}

func (w OntologyEditWitness) validateRequest(requestID string, revision uint64) error {
	if w != "" && (strings.TrimSpace(requestID) == "" || revision == 0) {
		return fmt.Errorf("expectedWitness requires a requestId and a positive expectedRevision")
	}
	return nil
}

func editSessionWitness(id string, revision uint64, ops []OntologyEditOp, bases []ontology.EditBaseDocument) OntologyEditWitness {
	if len(bases) == 0 {
		bases = []ontology.EditBaseDocument{}
	}
	return OntologyEditWitness(ontologyCommitSubmissionHash(id, revision, ops, bases))
}

func (w OntologyEditWitness) checkSnapshot(id string, revision uint64, snapshot *OntologyEditSessionSnapshot) error {
	if snapshot == nil || snapshot.Version != 3 || snapshot.SessionID != id || snapshot.Revision != revision ||
		editSessionWitness(id, revision, snapshot.Ops, snapshot.BaseDocuments) != w {
		return fmt.Errorf("edit session witness changed: expected the matching version 3 snapshot")
	}
	return nil
}

func (session *ontologyEditSession) checkEditGuardLocked(revision uint64, witness OntologyEditWitness, bases []ontology.EditBaseDocument) error {
	if revision != 0 && revision != session.Revision {
		return fmt.Errorf("edit session revision changed: expected %d, current %d", revision, session.Revision)
	}
	if witness != "" && witness != editSessionWitness(session.ID, session.Revision, session.Ops, bases) {
		return fmt.Errorf("edit session witness changed: current revision %d", session.Revision)
	}
	return nil
}
