package ingress_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
)

var (
	_          func(hosted.Binding, []byte, func(context.Context, hosted.Delivery) error) (http.Handler, error) = ingress.New
	testSecret                                                                                                  = []byte("super-secret-webhook-signing-key-canary-98765")
)

func testBinding(branch string) hosted.Binding {
	if branch == "" {
		branch = "main"
	}
	return hosted.Binding{
		InstallationID: 101,
		OwnerID:        202,
		RepoID:         303,
		Branch:         branch,
	}
}

func signRaw(event, deliveryID string, raw []byte, secret []byte, contentType string) http.Header {
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	h := make(http.Header)
	h.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	h.Set("X-GitHub-Event", event)
	h.Set("X-GitHub-Delivery", deliveryID)
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return h
}

func signJSON(t *testing.T, event, deliveryID string, payload any, secret []byte) (http.Header, []byte) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return signRaw(event, deliveryID, raw, secret, "application/json"), raw
}

func makePushPayload(b hosted.Binding, before, after string, forced, deleted bool) map[string]any {
	return map[string]any{
		"ref":          ingress.Ref(b),
		"before":       before,
		"after":        after,
		"forced":       forced,
		"deleted":      deleted,
		"installation": map[string]any{"id": b.InstallationID},
		"repository": map[string]any{
			"id":    b.RepoID,
			"owner": map[string]any{"id": b.OwnerID},
		},
	}
}

func postWebhook(t *testing.T, h http.Handler, method, path string, hdr http.Header, body []byte) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	for k, vals := range hdr {
		req.Header[k] = append([]string(nil), vals...)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestBindingValidationAndOpaqueKey(t *testing.T) {
	b := testBinding("release/v1.2")
	if got := ingress.Ref(b); got != "refs/heads/release/v1.2" {
		t.Fatalf("unexpected ref %q", got)
	}
	key, err := ingress.OpaqueKey(b)
	if err != nil {
		t.Fatalf("OpaqueKey failed: %v", err)
	}
	if len(key) != 32 {
		t.Fatalf("expected 32-hex key, got %q", key)
	}
	if strings.Contains(key, "release") || strings.Contains(key, "303") {
		t.Fatalf("opaque key leaked binding data: %q", key)
	}
	key2, err := ingress.OpaqueKey(testBinding("release/v1.2"))
	if err != nil || key != key2 {
		t.Fatalf("OpaqueKey not deterministic: %q vs %q (err=%v)", key, key2, err)
	}
	mainKey, err := ingress.OpaqueKey(testBinding("main"))
	if err != nil || mainKey == key {
		t.Fatalf("distinct branches produced colliding opaque keys")
	}

	sum := sha256.Sum256([]byte("rhizome-github-binding-v1:101:202:303:main"))
	wantMainKey := hex.EncodeToString(sum[:])[:32]
	if mainKey != wantMainKey {
		t.Fatalf("OpaqueKey(main)=%q, want %q", mainKey, wantMainKey)
	}

	badBindings := []hosted.Binding{
		{InstallationID: 0, OwnerID: 2, RepoID: 3, Branch: "main"},
		{InstallationID: -1, OwnerID: 2, RepoID: 3, Branch: "main"},
		{InstallationID: 1, OwnerID: 0, RepoID: 3, Branch: "main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 0, Branch: "main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: ""},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "refs/heads/main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "../main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main..other"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main@{1}"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main.lock"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "/main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main/"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "a//b"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "-bad"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "@"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main."},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "a/.hidden"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "has space"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "bad\x00null"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: strings.Repeat("a", 256)},
	}
	for _, bad := range badBindings {
		if err := ingress.ValidateBinding(bad); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
		if _, err := ingress.New(bad, testSecret, func(context.Context, hosted.Delivery) error { return nil }); err == nil {
			t.Fatalf("expected ingress.New error for %+v", bad)
		}
	}
	if _, err := ingress.New(testBinding("main"), nil, func(context.Context, hosted.Delivery) error { return nil }); err == nil {
		t.Fatal("expected error for empty secret")
	}
	if _, err := ingress.New(testBinding("main"), testSecret, nil); err == nil {
		t.Fatal("expected error for nil enqueue")
	}
}

func TestWebhookPushForceDeleteCreateAndPing(t *testing.T) {
	b := testBinding("main")
	var got []hosted.Delivery
	h, err := ingress.New(b, testSecret, func(_ context.Context, d hosted.Delivery) error {
		got = append(got, d)
		return nil
	})
	if err != nil {
		t.Fatalf("ingress.New: %v", err)
	}

	hdr, body := signJSON(t, "ping", "d-ping", map[string]any{"zen": "keep it simple"}, testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusOK {
		t.Fatalf("ping status=%d, want 200", rec.Code)
	}
	if len(got) != 0 {
		t.Fatalf("ping should not enqueue, got %+v", got)
	}

	hdr, body = signJSON(t, "push", "d-push-1", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("push status=%d, want 202", rec.Code)
	}

	hdr, body = signJSON(t, "push", "d-force-1", makePushPayload(b, strings.Repeat("2", 40), strings.Repeat("3", 40), true, false), testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("force push status=%d, want 202", rec.Code)
	}

	hdr, body = signJSON(t, "push", "d-del-push", makePushPayload(b, strings.Repeat("3", 40), strings.Repeat("0", 40), false, true), testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("push delete status=%d, want 202", rec.Code)
	}

	hdr, body = signJSON(t, "push", "d-zero-sha", makePushPayload(b, strings.Repeat("3", 40), strings.Repeat("0", 40), false, false), testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("push zero-sha status=%d, want 202", rec.Code)
	}

	hdr, body = signJSON(t, "delete", "d-del-ev", map[string]any{
		"ref_type":     "branch",
		"ref":          "main",
		"installation": map[string]any{"id": 101},
		"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
	}, testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("delete branch status=%d, want 202", rec.Code)
	}

	hdr, body = signJSON(t, "delete", "d-del-tag", map[string]any{
		"ref_type":     "tag",
		"ref":          "main",
		"installation": map[string]any{"id": 101},
		"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
	}, testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete tag status=%d body=%q, want 204 empty", rec.Code, rec.Body.String())
	}

	hdr, body = signJSON(t, "create", "d-create", map[string]any{
		"ref_type":     "branch",
		"ref":          "main",
		"installation": map[string]any{"id": 101},
		"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
	}, testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
		t.Fatalf("create branch status=%d, want 202", rec.Code)
	}

	want := []hosted.Delivery{
		{ID: "d-push-1", Kind: ingress.KindPush, UserID: 0, Scope: hosted.SyncOnly},
		{ID: "d-force-1", Kind: ingress.KindPushForced, UserID: 0, Scope: hosted.InvalidateBinding},
		{ID: "d-del-push", Kind: ingress.KindBranchDeleted, UserID: 0, Scope: hosted.InvalidateBinding},
		{ID: "d-zero-sha", Kind: ingress.KindBranchDeleted, UserID: 0, Scope: hosted.InvalidateBinding},
		{ID: "d-del-ev", Kind: ingress.KindBranchDeleted, UserID: 0, Scope: hosted.InvalidateBinding},
		{ID: "d-create", Kind: ingress.KindBranchCreated, UserID: 0, Scope: hosted.SyncOnly},
	}
	if len(got) != len(want) {
		t.Fatalf("deliveries len=%d, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delivery[%d] = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestWebhookAccessSignalsUserIDAndTransferScope(t *testing.T) {
	b := testBinding("main")
	var got []hosted.Delivery
	h, err := ingress.New(b, testSecret, func(_ context.Context, d hosted.Delivery) error {
		got = append(got, d)
		return nil
	})
	if err != nil {
		t.Fatalf("ingress.New: %v", err)
	}

	cases := []struct {
		name    string
		event   string
		payload map[string]any
		want    hosted.Delivery
	}{
		{
			name:  "installation deleted",
			event: "installation",
			payload: map[string]any{
				"action":       "deleted",
				"installation": map[string]any{"id": 101, "account": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationDeleted, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "installation account mismatch fences",
			event: "installation",
			payload: map[string]any{
				"action":       "created",
				"installation": map[string]any{"id": 101, "account": map[string]any{"id": 999}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationDeleted, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "installation suspend",
			event: "installation",
			payload: map[string]any{
				"action":       "suspend",
				"installation": map[string]any{"id": 101, "account": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationSuspend, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "installation permissions",
			event: "installation",
			payload: map[string]any{
				"action":       "new_permissions_accepted",
				"installation": map[string]any{"id": 101, "account": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationPermissions, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "installation unsuspend sync only",
			event: "installation",
			payload: map[string]any{
				"action":       "unsuspend",
				"installation": map[string]any{"id": 101, "account": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationUnsuspend, Scope: hosted.SyncOnly},
		},
		{
			name:  "installation repos removed",
			event: "installation_repositories",
			payload: map[string]any{
				"action":               "removed",
				"installation":         map[string]any{"id": 101},
				"repositories_removed": []any{map[string]any{"id": 999}, map[string]any{"id": 303}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationRepoRemoved, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "installation repos added",
			event: "installation_repositories",
			payload: map[string]any{
				"action":             "added",
				"installation":       map[string]any{"id": 101},
				"repositories_added": []any{map[string]any{"id": 303}},
			},
			want: hosted.Delivery{Kind: ingress.KindInstallationRepoAdded, Scope: hosted.SyncOnly},
		},
		{
			name:  "repository transferred matching previous org owner",
			event: "repository",
			payload: map[string]any{
				"action":       "transferred",
				"installation": map[string]any{"id": 888},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 999}},
				"changes":      map[string]any{"owner": map[string]any{"from": map[string]any{"organization": map[string]any{"id": 202}}}},
			},
			want: hosted.Delivery{Kind: ingress.KindRepoTransferred, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "repository transferred matching previous user owner",
			event: "repository",
			payload: map[string]any{
				"action":       "transferred",
				"installation": map[string]any{"id": 888},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 999}},
				"changes":      map[string]any{"owner": map[string]any{"from": map[string]any{"user": map[string]any{"id": 202}}}},
			},
			want: hosted.Delivery{Kind: ingress.KindRepoTransferred, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "repository deleted",
			event: "repository",
			payload: map[string]any{
				"action":       "deleted",
				"installation": map[string]any{"id": 101},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindRepoDeleted, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "repository privatized",
			event: "repository",
			payload: map[string]any{
				"action":       "privatized",
				"installation": map[string]any{"id": 101},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindRepoPrivatized, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "repository renamed sync only",
			event: "repository",
			payload: map[string]any{
				"action":       "renamed",
				"installation": map[string]any{"id": 101},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindRepoRenamed, Scope: hosted.SyncOnly},
		},
		{
			name:  "member removed with known user ID",
			event: "member",
			payload: map[string]any{
				"action":       "removed",
				"installation": map[string]any{"id": 101},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
				"member":       map[string]any{"id": 4401},
			},
			want: hosted.Delivery{Kind: ingress.KindMemberRemoved, UserID: 4401, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "member removed missing user ID invalidates all",
			event: "member",
			payload: map[string]any{
				"action":       "removed",
				"installation": map[string]any{"id": 101},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindMemberRemoved, UserID: 0, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "member edited malformed user ID invalidates all",
			event: "member",
			payload: map[string]any{
				"action":       "edited",
				"installation": map[string]any{"id": 101},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
				"member":       map[string]any{"id": "not-an-int"},
			},
			want: hosted.Delivery{Kind: ingress.KindMemberEdited, UserID: 0, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "membership removed with known user ID",
			event: "membership",
			payload: map[string]any{
				"action":       "removed",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
				"member":       map[string]any{"id": 4402},
			},
			want: hosted.Delivery{Kind: ingress.KindMembershipRemoved, UserID: 4402, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "membership removed missing user ID invalidates all",
			event: "membership",
			payload: map[string]any{
				"action":       "removed",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
			},
			want: hosted.Delivery{Kind: ingress.KindMembershipRemoved, UserID: 0, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "organization member_removed via membership.user.id",
			event: "organization",
			payload: map[string]any{
				"action":       "member_removed",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
				"membership":   map[string]any{"user": map[string]any{"id": 4403}},
			},
			want: hosted.Delivery{Kind: ingress.KindOrgMemberRemoved, UserID: 4403, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "organization member_removed missing membership invalidates all",
			event: "organization",
			payload: map[string]any{
				"action":       "member_removed",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
			},
			want: hosted.Delivery{Kind: ingress.KindOrgMemberRemoved, UserID: 0, Scope: hosted.InvalidateUsers},
		},
		{
			name:  "team removed from repository",
			event: "team",
			payload: map[string]any{
				"action":       "removed_from_repository",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
				"repository":   map[string]any{"id": 303, "owner": map[string]any{"id": 202}},
			},
			want: hosted.Delivery{Kind: ingress.KindTeamRemovedFromRepo, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "team edited",
			event: "team",
			payload: map[string]any{
				"action":       "edited",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
			},
			want: hosted.Delivery{Kind: ingress.KindTeamEdited, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "team deleted",
			event: "team",
			payload: map[string]any{
				"action":       "deleted",
				"installation": map[string]any{"id": 101},
				"organization": map[string]any{"id": 202},
			},
			want: hosted.Delivery{Kind: ingress.KindTeamDeleted, Scope: hosted.InvalidateBinding},
		},
		{
			name:  "github app authorization revoked",
			event: "github_app_authorization",
			payload: map[string]any{
				"action": "revoked",
				"sender": map[string]any{"id": 5001},
			},
			want: hosted.Delivery{Kind: ingress.KindAppAuthRevoked, UserID: 5001, Scope: hosted.InvalidateUsers},
		},
		{
			name:    "meta deleted",
			event:   "meta",
			payload: map[string]any{"action": "deleted"},
			want:    hosted.Delivery{Kind: ingress.KindMetaDeleted, Scope: hosted.InvalidateBinding},
		},
	}

	for idx, tc := range cases {
		id := fmt.Sprintf("del-case-%d", idx)
		hdr, body := signJSON(t, tc.event, id, tc.payload, testSecret)
		rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body)
		if rec.Code != http.StatusAccepted {
			t.Fatalf("%s: status=%d, want 202", tc.name, rec.Code)
		}
		want := tc.want
		want.ID = id
		if got[len(got)-1] != want {
			t.Fatalf("%s: got %+v, want %+v", tc.name, got[len(got)-1], want)
		}
	}
}

func TestWebhookStrictValidationHeadersSignatureAndLimits(t *testing.T) {
	b := testBinding("main")
	var enqueued []hosted.Delivery
	h, err := ingress.NewWithConfig(ingress.Config{
		Binding: b,
		Secret:  testSecret,
		Enqueue: func(_ context.Context, d hosted.Delivery) error {
			enqueued = append(enqueued, d)
			return nil
		},
		MaxBodyBytes: 4096,
		MaxJSONDepth: 8,
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}

	if rec := postWebhook(t, h, http.MethodPost, "/webhook", nil, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("empty body status=%d, want 400", rec.Code)
	}

	if rec := postWebhook(t, h, http.MethodPost, "/webhook", nil, bytes.Repeat([]byte("x"), 4097)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body status=%d, want 413", rec.Code)
	}

	badSigHdr := http.Header{
		"X-Hub-Signature-256": {"sha256=" + strings.Repeat("0", 64)},
		"X-GitHub-Event":      {"push"},
		"X-GitHub-Delivery":   {"d-1"},
	}
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", badSigHdr, []byte("{not-json")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("invalid sig on bad json status=%d, want 401", rec.Code)
	}

	hdr, body := signJSON(t, "push", "d-ok", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, append(append([]byte(nil), body...), ' ')); rec.Code != http.StatusUnauthorized {
		t.Fatalf("tampered body status=%d, want 401", rec.Code)
	}

	wrongHdr, wrongBody := signJSON(t, "ping", "d-wrong", map[string]any{}, []byte("wrong-secret"))
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", wrongHdr, wrongBody); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret status=%d, want 401", rec.Code)
	}

	upperHdr := hdr.Clone()
	upperHdr.Set("X-Hub-Signature-256", strings.ToUpper(hdr.Get("X-Hub-Signature-256")))
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", upperHdr, body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("uppercase hex sig status=%d, want 401", rec.Code)
	}

	sha1Hdr := http.Header{
		"X-Hub-Signature":   {"sha1=" + strings.Repeat("a", 40)},
		"X-GitHub-Event":    {"push"},
		"X-GitHub-Delivery": {"d-sha1"},
	}
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", sha1Hdr, body); rec.Code != http.StatusUnauthorized {
		t.Fatalf("sha1 only status=%d, want 401", rec.Code)
	}

	formHdr := signRaw("push", "d-form", body, testSecret, "application/x-www-form-urlencoded")
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", formHdr, body); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("form content-type status=%d, want 415", rec.Code)
	}
	commaCTHdr := signRaw("push", "d-comma-ct", body, testSecret, "application/json; charset=utf-8, text/plain")
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", commaCTHdr, body); rec.Code != http.StatusBadRequest {
		t.Fatalf("comma-joined content-type status=%d, want 400", rec.Code)
	}

	dupSliceHdr := hdr.Clone()
	dupSliceHdr.Add("X-Hub-Signature-256", hdr.Get("X-Hub-Signature-256"))
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", dupSliceHdr, body); rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate slice header status=%d, want 400", rec.Code)
	}
	dupCaseHdr := hdr.Clone()
	dupCaseHdr["x-hub-signature-256"] = []string{hdr.Get("X-Hub-Signature-256")}
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", dupCaseHdr, body); rec.Code != http.StatusBadRequest {
		t.Fatalf("case-colliding duplicate header status=%d, want 400", rec.Code)
	}

	rawDup := []byte(`{"ref":"refs/heads/other","ref":"refs/heads/main"}`)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", signRaw("push", "d-dup-key", rawDup, testSecret, ""), rawDup); rec.Code != http.StatusBadRequest {
		t.Fatalf("duplicate json key status=%d, want 400", rec.Code)
	}

	rawDeep := []byte(strings.Repeat(`{"a":`, 12) + "1" + strings.Repeat("}", 12))
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", signRaw("push", "d-deep", rawDeep, testSecret, ""), rawDeep); rec.Code != http.StatusBadRequest {
		t.Fatalf("deep json status=%d, want 400", rec.Code)
	}

	for name, rawBad := range map[string][]byte{
		"nan":          []byte(`{"x":NaN}`),
		"trailing":     []byte(`{"zen":"ok"}{}`),
		"invalid-utf8": {0x7b, 0x22, 0xff, 0x22, 0x3a, 0x31, 0x7d},
	} {
		if rec := postWebhook(t, h, http.MethodPost, "/webhook", signRaw("push", "d-"+name, rawBad, testSecret, ""), rawBad); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status=%d, want 400", name, rec.Code)
		}
	}

	for _, mismatch := range []hosted.Binding{
		{InstallationID: 101, OwnerID: 202, RepoID: 303, Branch: "main-2"},
		{InstallationID: 101, OwnerID: 202, RepoID: 303, Branch: "main/extra"},
		{InstallationID: 999, OwnerID: 202, RepoID: 303, Branch: "main"},
		{InstallationID: 101, OwnerID: 999, RepoID: 303, Branch: "main"},
		{InstallationID: 101, OwnerID: 202, RepoID: 999, Branch: "main"},
	} {
		mh, mb := signJSON(t, "push", "d-ignore", makePushPayload(mismatch, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
		if rec := postWebhook(t, h, http.MethodPost, "/webhook", mh, mb); rec.Code != http.StatusNoContent {
			t.Fatalf("mismatch %+v status=%d, want 204", mismatch, rec.Code)
		}
	}

	badPayloads := []string{
		`{"ref":"refs/heads/main","installation":{"id":true},"repository":{"id":303,"owner":{"id":202}}}`,
		`{"ref":"refs/heads/main","installation":{"id":"101"},"repository":{"id":303,"owner":{"id":202}}}`,
		`{"ref":"refs/heads/main","installation":{"id":101.0},"repository":{"id":303,"owner":{"id":202}}}`,
		`{"ref":"refs/heads/main","installation":{"id":101},"repository":{"id":0,"owner":{"id":202}}}`,
		`{"ref":"refs/heads/main","installation":{"id":101},"repository":{"id":303,"owner":{"id":202}},"forced":"yes"}`,
	}
	for i, rawBad := range badPayloads {
		rh := signRaw("push", fmt.Sprintf("d-bad-%d", i), []byte(rawBad), testSecret, "application/json")
		if rec := postWebhook(t, h, http.MethodPost, "/webhook", rh, []byte(rawBad)); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad payload %d status=%d, want 400", i, rec.Code)
		}
	}

	badEventPayloads := []struct {
		event string
		raw   string
	}{
		{"installation", `{"action":"deleted","installation":{"id":101}}`},
		{"installation_repositories", `{"action":"removed","installation":{"id":101},"repositories_removed":[{"id":"bad"}]}`},
		{"github_app_authorization", `{"action":"revoked"}`},
		{"team", `{"action":"edited","installation":{"id":101},"organization":{"id":202},"repository":{"id":0,"owner":{"id":202}}}`},
	}
	for _, tc := range badEventPayloads {
		rh := signRaw(tc.event, "d-bad-"+tc.event, []byte(tc.raw), testSecret, "application/json")
		if rec := postWebhook(t, h, http.MethodPost, "/webhook", rh, []byte(tc.raw)); rec.Code != http.StatusBadRequest {
			t.Fatalf("bad %s payload status=%d, want 400", tc.event, rec.Code)
		}
	}

	if len(enqueued) != 0 {
		t.Fatalf("expected zero enqueued deliveries, got %+v", enqueued)
	}
}

func TestWebhookSecretRedactionAndEnqueueFailure(t *testing.T) {
	b := testBinding("release/v1.0")
	secretCopy := append([]byte(nil), testSecret...)
	var mu sync.Mutex
	var seen []hosted.Delivery
	fail := true

	h, err := ingress.NewWithConfig(ingress.Config{
		Binding: b,
		Secret:  secretCopy,
		Enqueue: func(_ context.Context, d hosted.Delivery) error {
			mu.Lock()
			defer mu.Unlock()
			if fail {
				return fmt.Errorf("backend error leaking %s", string(testSecret))
			}
			seen = append(seen, d)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}
	clear(secretCopy)

	for _, repr := range []string{h.String(), fmt.Sprintf("%v", h), fmt.Sprintf("%+v", h), fmt.Sprintf("%#v", h)} {
		if strings.Contains(repr, string(testSecret)) {
			t.Fatalf("handler formatting leaked secret: %q", repr)
		}
	}
	if redacted := ingress.Redact("failed: "+string(testSecret), string(testSecret)); strings.Contains(redacted, string(testSecret)) || !strings.Contains(redacted, "[REDACTED]") {
		t.Fatalf("Redact failed: %q", redacted)
	}

	hdr, body := signJSON(t, "push", "del-retry-1", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("enqueue failure status=%d, want 503", rec.Code)
	}
	if strings.Contains(rec.Body.String(), string(testSecret)) || strings.Contains(fmt.Sprint(rec.Header()), string(testSecret)) {
		t.Fatalf("error response leaked secret")
	}
	if len(seen) != 0 {
		t.Fatalf("failed enqueue should not record delivery")
	}

	fail = false
	for range 2 {
		if rec := postWebhook(t, h, http.MethodPost, "/webhook", hdr, body); rec.Code != http.StatusAccepted {
			t.Fatalf("retry status=%d, want 202", rec.Code)
		}
	}
	if len(seen) != 2 || seen[0].ID != "del-retry-1" || seen[0].Kind != ingress.KindPush {
		t.Fatalf("unexpected deliveries after retry: %+v", seen)
	}

	badBranch := testBinding("release/v1.0-extra")
	bh, bb := signJSON(t, "push", "slash-2", makePushPayload(badBranch, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
	if rec := postWebhook(t, h, http.MethodPost, "/webhook", bh, bb); rec.Code != http.StatusNoContent {
		t.Fatalf("slash prefix collision status=%d, want 204", rec.Code)
	}
}

func TestHTTPWebhookLoopbackEndToEndAndConcurrency(t *testing.T) {
	b := testBinding("main")
	var mu sync.Mutex
	var seen []hosted.Delivery
	h, err := ingress.NewWithConfig(ingress.Config{
		Binding: b,
		Secret:  testSecret,
		Enqueue: func(_ context.Context, d hosted.Delivery) error {
			mu.Lock()
			seen = append(seen, d)
			mu.Unlock()
			return nil
		},
		MaxBodyBytes: 2048,
	})
	if err != nil {
		t.Fatalf("NewWithConfig: %v", err)
	}

	srv := httptest.NewServer(h)
	defer srv.Close()

	send := func(method, path string, hdr http.Header, body []byte) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest: %v", err)
		}
		for k, vals := range hdr {
			req.Header[k] = append([]string(nil), vals...)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatalf("client Do: %v", err)
		}
		defer resp.Body.Close()
		out, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("ReadAll: %v", err)
		}
		return resp.StatusCode, out
	}

	hdr, body := signJSON(t, "push", "http-1", makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), true, false), testSecret)
	code, respBody := send(http.MethodPost, "/webhook", hdr, body)
	if code != http.StatusAccepted {
		t.Fatalf("valid force-push status=%d, want 202", code)
	}
	var statusPayload map[string]int
	if err := json.Unmarshal(respBody, &statusPayload); err != nil || statusPayload["status"] != 202 {
		t.Fatalf("unexpected response body %q (err=%v)", string(respBody), err)
	}

	if code, _ := send(http.MethodPost, "/webhook", hdr, append(append([]byte(nil), body...), '!')); code != http.StatusUnauthorized {
		t.Fatalf("tampered status=%d, want 401", code)
	}
	if code, _ := send(http.MethodPost, "/webhook", hdr, bytes.Repeat([]byte("x"), 3000)); code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized status=%d, want 413", code)
	}
	if code, _ := send(http.MethodGet, "/webhook", nil, nil); code != http.StatusMethodNotAllowed {
		t.Fatalf("GET status=%d, want 405", code)
	}
	if code, _ := send(http.MethodPost, "/other", hdr, body); code != http.StatusNotFound {
		t.Fatalf("wrong path status=%d, want 404", code)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ch, cb := signJSON(t, "push", fmt.Sprintf("conc-%d", idx), makePushPayload(b, strings.Repeat("1", 40), strings.Repeat("2", 40), false, false), testSecret)
			if c, _ := send(http.MethodPost, "/webhook", ch, cb); c != http.StatusAccepted {
				t.Errorf("concurrent delivery %d status=%d, want 202", idx, c)
			}
		}(i)
	}
	wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 9 {
		t.Fatalf("expected 9 deliveries, got %d", len(seen))
	}
	if seen[0].Kind != ingress.KindPushForced || seen[0].Scope != hosted.InvalidateBinding {
		t.Fatalf("unexpected first delivery: %+v", seen[0])
	}
}
