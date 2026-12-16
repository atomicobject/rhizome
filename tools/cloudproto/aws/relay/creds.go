package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

const (
	defaultECSBaseURL  = "http://169.254.170.2"
	defaultIMDSBaseURL = "http://169.254.169.254"
	maxCredRespBytes   = 64 << 10
	maxAuthTokenBytes  = 16 << 10
)

type credentialOptions struct {
	ecsBaseURL  string
	imdsBaseURL string
	getenv      func(string) string
	readFile    func(string) ([]byte, error)
}

func buildCredentialsProvider(opts credentialOptions) (aws.CredentialsProvider, error) {
	getenv := opts.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	readFile := opts.readFile
	if readFile == nil {
		readFile = os.ReadFile
	}

	accessKey := strings.TrimSpace(getenv("AWS_ACCESS_KEY_ID"))
	secretKey := strings.TrimSpace(getenv("AWS_SECRET_ACCESS_KEY"))
	sessionToken := strings.TrimSpace(getenv("AWS_SESSION_TOKEN"))
	if accessKey != "" || secretKey != "" {
		if accessKey == "" || secretKey == "" {
			return nil, errors.New("incomplete static AWS credentials in environment")
		}
		return credentials.NewStaticCredentialsProvider(accessKey, secretKey, sessionToken), nil
	}

	relURI := strings.TrimSpace(getenv("AWS_CONTAINER_CREDENTIALS_RELATIVE_URI"))
	fullURI := strings.TrimSpace(getenv("AWS_CONTAINER_CREDENTIALS_FULL_URI"))
	if relURI != "" || fullURI != "" {
		baseURL := opts.ecsBaseURL
		if baseURL == "" {
			baseURL = defaultECSBaseURL
		}
		targetURL, err := resolveECSCredentialsURL(baseURL, relURI, fullURI)
		if err != nil {
			return nil, err
		}
		provider := &ecsCredentialsProvider{
			endpoint:  targetURL,
			authToken: strings.TrimSpace(getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN")),
			tokenFile: strings.TrimSpace(getenv("AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE")),
			readFile:  readFile,
			client:    newMetadataHTTPClient(10 * time.Second),
		}
		return aws.NewCredentialsCache(provider), nil
	}

	imdsBase := opts.imdsBaseURL
	if imdsBase == "" {
		imdsBase = defaultIMDSBaseURL
	}
	provider := &imdsv2CredentialsProvider{
		baseURL: strings.TrimRight(imdsBase, "/"),
		client:  newMetadataHTTPClient(5 * time.Second),
	}
	return aws.NewCredentialsCache(provider), nil
}

func newMetadataHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		Transport: &http.Transport{
			Proxy:               nil,
			DisableKeepAlives:   true,
			TLSHandshakeTimeout: 5 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("metadata HTTP redirects are disabled")
		},
	}
}

func resolveECSCredentialsURL(baseURL, relURI, fullURI string) (string, error) {
	if relURI != "" {
		if !strings.HasPrefix(relURI, "/") || strings.Contains(relURI, "..") || strings.ContainsAny(relURI, " \t\r\n") {
			return "", errors.New("invalid ECS relative credentials URI")
		}
		return strings.TrimRight(baseURL, "/") + relURI, nil
	}
	u, err := url.Parse(fullURI)
	if err != nil || u.Host == "" || u.User != nil {
		return "", errors.New("invalid ECS full credentials URI")
	}
	host := u.Hostname()
	switch u.Scheme {
	case "https":
		return u.String(), nil
	case "http":
		if host == "169.254.170.2" || host == "169.254.170.23" || host == "127.0.0.1" || host == "::1" || host == "localhost" {
			return u.String(), nil
		}
		return "", errors.New("HTTP ECS credentials URI must target loopback or link-local endpoint")
	default:
		return "", errors.New("unsupported ECS credentials URI scheme")
	}
}

type ecsCredentialsProvider struct {
	endpoint  string
	authToken string
	tokenFile string
	readFile  func(string) ([]byte, error)
	client    *http.Client
}

type metadataCredsPayload struct {
	Code            string `json:"Code"`
	AccessKeyID     string `json:"AccessKeyId"`
	SecretAccessKey string `json:"SecretAccessKey"`
	Token           string `json:"Token"`
	Expiration      string `json:"Expiration"`
}

func (p *ecsCredentialsProvider) Retrieve(ctx context.Context) (aws.Credentials, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoint, nil)
	if err != nil {
		return aws.Credentials{}, errors.New("build ECS credentials request failed")
	}
	authHeader, err := p.loadAuthHeader()
	if err != nil {
		return aws.Credentials{}, err
	}
	if authHeader != "" {
		req.Header.Set("Authorization", authHeader)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return aws.Credentials{}, errors.New("ECS credentials request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return aws.Credentials{}, fmt.Errorf("ECS credentials endpoint returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCredRespBytes+1))
	if err != nil || len(body) > maxCredRespBytes {
		return aws.Credentials{}, errors.New("ECS credentials response exceeds bounds")
	}
	return parseMetadataCredentials(body, false, "ecs-container")
}

func (p *ecsCredentialsProvider) loadAuthHeader() (string, error) {
	if p.tokenFile != "" {
		raw, err := p.readFile(p.tokenFile)
		if err != nil || len(raw) == 0 || len(raw) > maxAuthTokenBytes {
			return "", errors.New("failed to read ECS authorization token file")
		}
		token := strings.TrimSpace(string(raw))
		if token == "" || strings.ContainsAny(token, "\r\n") {
			return "", errors.New("invalid ECS authorization token file content")
		}
		return token, nil
	}
	if strings.ContainsAny(p.authToken, "\r\n") {
		return "", errors.New("invalid ECS authorization token")
	}
	return p.authToken, nil
}

type imdsv2CredentialsProvider struct {
	baseURL string
	client  *http.Client
}

func (p *imdsv2CredentialsProvider) Retrieve(ctx context.Context) (aws.Credentials, error) {
	token, err := p.fetchToken(ctx)
	if err != nil {
		return aws.Credentials{}, err
	}
	roleName, err := p.fetchRoleName(ctx, token)
	if err != nil {
		return aws.Credentials{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/latest/meta-data/iam/security-credentials/"+roleName, nil)
	if err != nil {
		return aws.Credentials{}, errors.New("build IMDSv2 credentials request failed")
	}
	req.Header.Set("X-aws-ec2-metadata-token", token)
	resp, err := p.client.Do(req)
	if err != nil {
		return aws.Credentials{}, errors.New("IMDSv2 credentials request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return aws.Credentials{}, fmt.Errorf("IMDSv2 credentials returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCredRespBytes+1))
	if err != nil || len(body) > maxCredRespBytes {
		return aws.Credentials{}, errors.New("IMDSv2 credentials response exceeds bounds")
	}
	return parseMetadataCredentials(body, true, "ec2-imdsv2")
}

func (p *imdsv2CredentialsProvider) fetchToken(ctx context.Context) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.baseURL+"/latest/api/token", nil)
	if err != nil {
		return "", errors.New("build IMDSv2 token request failed")
	}
	req.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "21600")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", errors.New("IMDSv2 token request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("IMDSv2 token endpoint returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAuthTokenBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxAuthTokenBytes {
		return "", errors.New("IMDSv2 token response invalid")
	}
	token := strings.TrimSpace(string(raw))
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return "", errors.New("IMDSv2 token invalid")
	}
	return token, nil
}

func (p *imdsv2CredentialsProvider) fetchRoleName(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.baseURL+"/latest/meta-data/iam/security-credentials/", nil)
	if err != nil {
		return "", errors.New("build IMDSv2 role request failed")
	}
	req.Header.Set("X-aws-ec2-metadata-token", token)
	resp, err := p.client.Do(req)
	if err != nil {
		return "", errors.New("IMDSv2 role lookup failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("IMDSv2 role lookup returned HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return "", errors.New("IMDSv2 role lookup read failed")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		if !isSafeIAMRoleName(name) {
			return "", errors.New("IMDSv2 returned invalid role name")
		}
		return name, nil
	}
	return "", errors.New("IMDSv2 returned no IAM role")
}

func isSafeIAMRoleName(name string) bool {
	if len(name) == 0 || len(name) > 128 || strings.Contains(name, "..") {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '+' && c != '=' && c != ',' && c != '.' && c != '@' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func parseMetadataCredentials(body []byte, requireSuccessCode bool, source string) (aws.Credentials, error) {
	var payload metadataCredsPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		return aws.Credentials{}, errors.New("malformed credentials JSON")
	}
	if requireSuccessCode && payload.Code != "Success" {
		return aws.Credentials{}, errors.New("IMDSv2 credentials status not Success")
	}
	if payload.AccessKeyID == "" || payload.SecretAccessKey == "" {
		return aws.Credentials{}, errors.New("credentials payload missing key fields")
	}
	var expires time.Time
	canExpire := false
	if payload.Expiration != "" {
		t, err := time.Parse(time.RFC3339, payload.Expiration)
		if err != nil {
			return aws.Credentials{}, errors.New("credentials expiration timestamp invalid")
		}
		expires = t
		canExpire = true
	}
	return aws.Credentials{
		AccessKeyID:     payload.AccessKeyID,
		SecretAccessKey: payload.SecretAccessKey,
		SessionToken:    payload.Token,
		Source:          source,
		CanExpire:       canExpire,
		Expires:         expires,
	}, nil
}
