package fixture

import "time"

type Options struct {
	Clock func() time.Time
}

type UserOptions struct {
	Contents       *string
	ClearContents  bool
	Suspended      *bool
	InInstallation *bool
	LocalRevoked   *bool
	LocalExpiresAt *time.Time
}

type FaultRule struct {
	EndpointPrefix string
	Status         int
	Body           []byte
	Headers        map[string]string
	Count          int
	Delay          time.Duration
}

type RequestRecord struct {
	Method   string
	Path     string
	AuthKind string
	Status   int
}

type fixtureUser struct {
	subject            string
	linkedGitHubUserID int64
	actualGitHubUserID int64
	token              string
	pull               bool
	contentsPermission string
	hasContentsPerm    bool
	suspended          bool
	tokenRevoked       bool
	tokenExpired       bool
	localRevoked       bool
	localExpiresAt     time.Time
	inInstallation     bool
	oauthScopes        string
	login              string
}

type mintedInstToken struct {
	repoIDs     map[int64]bool
	permissions map[string]string
	expiresAt   time.Time
	revoked     bool
}

type activeFault struct {
	prefix    string
	status    int
	body      []byte
	headers   map[string]string
	remaining int
	unlimited bool
	delay     time.Duration
}

type apiResp struct {
	status  int
	headers map[string]string
	body    []byte
}
