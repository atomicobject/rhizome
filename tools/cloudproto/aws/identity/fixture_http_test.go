package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

// loopbackRedirectTransport routes every AWS SDK v2 request to the local
// httptest.Server while preserving the original AWS Host header, guaranteeing
// zero live network egress.
type loopbackRedirectTransport struct {
	targetAddr string
	base       http.RoundTripper
}

func (t *loopbackRedirectTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	origHost := clone.Host
	if origHost == "" {
		origHost = clone.URL.Host
	}
	clone.URL.Scheme = "http"
	clone.URL.Host = t.targetAddr
	clone.Host = origHost
	return t.base.RoundTrip(clone)
}

type awsHTTPFixture struct {
	env *SyntheticEnv

	mu          sync.Mutex
	serviceHits map[string]int
	s3Headers   map[string]http.Header
	authHeaders int
	lambdaFault func(fn string, payload []byte) (int, string, []byte, bool)
}

func newAWSHTTPFixture(t *testing.T, env *SyntheticEnv) (*awsHTTPFixture, aws.Config) {
	t.Helper()
	f := &awsHTTPFixture{
		env:         env,
		serviceHits: make(map[string]int),
		s3Headers:   make(map[string]http.Header),
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)

	httpClient := &http.Client{
		Transport: &loopbackRedirectTransport{
			targetAddr: srv.Listener.Addr().String(),
			base:       srv.Client().Transport,
		},
	}
	cfg := aws.Config{
		Region:      env.Region,
		Credentials: credentials.NewStaticCredentialsProvider("AKIAOFFLINETESTKEY01", "offline-secret-access-key-000000", ""),
		HTTPClient:  httpClient,
		Retryer:     func() aws.Retryer { return aws.NopRetryer{} },
	}
	return f, cfg
}

func (f *awsHTTPFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	if strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") {
		f.authHeaders++
	}
	f.mu.Unlock()

	host := strings.ToLower(r.Host)
	switch {
	case strings.HasPrefix(host, "sts."):
		f.recordHit("sts")
		f.handleSTS(w, r)
	case strings.Contains(host, ".s3.") || strings.HasPrefix(host, "s3."):
		f.recordHit("s3")
		f.handleS3(w, r)
	case strings.HasPrefix(host, "cloudformation."):
		f.recordHit("cloudformation")
		f.handleCFN(w, r)
	case strings.HasPrefix(host, "iam."):
		f.recordHit("iam")
		f.handleIAM(w, r)
	case strings.HasPrefix(host, "cognito-idp."):
		f.recordHit("cognito-idp")
		f.handleCognito(w, r)
	case strings.HasPrefix(host, "verifiedpermissions."):
		f.recordHit("verifiedpermissions")
		f.handleAVP(w, r)
	case strings.HasPrefix(host, "lambda."):
		f.recordHit("lambda")
		f.handleLambda(w, r)
	default:
		http.Error(w, "unknown aws fixture host: "+host, http.StatusBadRequest)
	}
}

func (f *awsHTTPFixture) recordHit(svc string) {
	f.mu.Lock()
	f.serviceHits[svc]++
	f.mu.Unlock()
}

func writeQueryError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "text/xml")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<ErrorResponse><Error><Type>Sender</Type><Code>%s</Code><Message>%s</Message></Error></ErrorResponse>`, xmlEscape(code), xmlEscape(msg))
}

func writeJSONError(w http.ResponseWriter, status int, contentType, code, msg string) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"__type": code, "message": msg})
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func (f *awsHTTPFixture) handleSTS(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	if r.Form.Get("Action") != "GetCallerIdentity" {
		writeQueryError(w, http.StatusBadRequest, "InvalidAction", "unsupported STS action")
		return
	}
	out, err := (&syntheticSTS{env: f.env}).GetCallerIdentity(r.Context(), &sts.GetCallerIdentityInput{})
	if err != nil {
		writeQueryError(w, http.StatusInternalServerError, "InternalFailure", err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/xml")
	fmt.Fprintf(w,
		`<GetCallerIdentityResponse xmlns="https://sts.amazonaws.com/doc/2011-06-15/"><GetCallerIdentityResult><UserId>%s</UserId><Account>%s</Account><Arn>%s</Arn></GetCallerIdentityResult></GetCallerIdentityResponse>`,
		xmlEscape(aws.ToString(out.UserId)), xmlEscape(aws.ToString(out.Account)), xmlEscape(aws.ToString(out.Arn)),
	)
}

func (f *awsHTTPFixture) handleS3(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	bucket := strings.SplitN(host, ".s3.", 2)[0]
	key := strings.TrimPrefix(r.URL.Path, "/")
	body, _ := io.ReadAll(r.Body)

	f.mu.Lock()
	f.s3Headers[r.Method+" "+key] = r.Header.Clone()
	f.mu.Unlock()

	owner := r.Header.Get("X-Amz-Expected-Bucket-Owner")
	switch r.Method {
	case http.MethodPut:
		out, err := (&syntheticS3{env: f.env}).PutObject(r.Context(), &s3.PutObjectInput{
			Bucket:              aws.String(bucket),
			Key:                 aws.String(key),
			Body:                bytes.NewReader(body),
			ContentType:         aws.String(r.Header.Get("Content-Type")),
			Tagging:             aws.String(r.Header.Get("X-Amz-Tagging")),
			ExpectedBucketOwner: aws.String(owner),
		})
		if err != nil {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, `<Error><Code>%s</Code><Message>%s</Message></Error>`, xmlEscape(awsErrorCode(err)), xmlEscape(awsErrorMessage(err)))
			return
		}
		w.Header().Set("ETag", aws.ToString(out.ETag))
		w.WriteHeader(http.StatusOK)
	case http.MethodDelete:
		f.env.mu.Lock()
		_, exists := f.env.S3Objects[S3ObjectKey{Bucket: bucket, Key: key}]
		f.env.mu.Unlock()
		if !exists {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `<Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message></Error>`)
			return
		}
		if _, err := (&syntheticS3{env: f.env}).DeleteObject(r.Context(), &s3.DeleteObjectInput{
			Bucket:              aws.String(bucket),
			Key:                 aws.String(key),
			ExpectedBucketOwner: aws.String(owner),
		}); err != nil {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, `<Error><Code>%s</Code><Message>%s</Message></Error>`, xmlEscape(awsErrorCode(err)), xmlEscape(awsErrorMessage(err)))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func parseIndexedForm(form url.Values, prefix string) []string {
	var out []string
	for idx := 1; ; idx++ {
		key := fmt.Sprintf("%s.member.%d", prefix, idx)
		if !form.Has(key) {
			break
		}
		out = append(out, form.Get(key))
	}
	return out
}

func (f *awsHTTPFixture) handleCFN(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	cfn := &syntheticCFN{env: f.env}
	action := r.Form.Get("Action")
	w.Header().Set("Content-Type", "text/xml")

	switch action {
	case "DescribeStacks":
		out, err := cfn.DescribeStacks(r.Context(), &cloudformation.DescribeStacksInput{StackName: aws.String(r.Form.Get("StackName"))})
		if err != nil {
			writeQueryError(w, http.StatusBadRequest, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		var b strings.Builder
		b.WriteString(`<DescribeStacksResponse xmlns="http://cloudformation.amazonaws.com/doc/2010-05-15/"><DescribeStacksResult><Stacks>`)
		for _, st := range out.Stacks {
			fmt.Fprintf(&b, `<member><StackName>%s</StackName><StackStatus>%s</StackStatus><Tags>`, xmlEscape(aws.ToString(st.StackName)), xmlEscape(string(st.StackStatus)))
			for _, tag := range st.Tags {
				fmt.Fprintf(&b, `<member><Key>%s</Key><Value>%s</Value></member>`, xmlEscape(aws.ToString(tag.Key)), xmlEscape(aws.ToString(tag.Value)))
			}
			b.WriteString(`</Tags><Outputs>`)
			for _, o := range st.Outputs {
				fmt.Fprintf(&b, `<member><OutputKey>%s</OutputKey><OutputValue>%s</OutputValue></member>`, xmlEscape(aws.ToString(o.OutputKey)), xmlEscape(aws.ToString(o.OutputValue)))
			}
			b.WriteString(`</Outputs></member>`)
		}
		b.WriteString(`</Stacks></DescribeStacksResult></DescribeStacksResponse>`)
		_, _ = w.Write([]byte(b.String()))

	case "CreateStack":
		in := &cloudformation.CreateStackInput{
			StackName:    aws.String(r.Form.Get("StackName")),
			TemplateBody: aws.String(r.Form.Get("TemplateBody")),
			OnFailure:    cfntypes.OnFailure(r.Form.Get("OnFailure")),
		}
		for _, capStr := range parseIndexedForm(r.Form, "Capabilities") {
			in.Capabilities = append(in.Capabilities, cfntypes.Capability(capStr))
		}
		for idx := 1; r.Form.Has(fmt.Sprintf("Parameters.member.%d.ParameterKey", idx)); idx++ {
			in.Parameters = append(in.Parameters, cfntypes.Parameter{
				ParameterKey:   aws.String(r.Form.Get(fmt.Sprintf("Parameters.member.%d.ParameterKey", idx))),
				ParameterValue: aws.String(r.Form.Get(fmt.Sprintf("Parameters.member.%d.ParameterValue", idx))),
			})
		}
		for idx := 1; r.Form.Has(fmt.Sprintf("Tags.member.%d.Key", idx)); idx++ {
			in.Tags = append(in.Tags, cfntypes.Tag{
				Key:   aws.String(r.Form.Get(fmt.Sprintf("Tags.member.%d.Key", idx))),
				Value: aws.String(r.Form.Get(fmt.Sprintf("Tags.member.%d.Value", idx))),
			})
		}
		out, err := cfn.CreateStack(r.Context(), in)
		if err != nil {
			writeQueryError(w, http.StatusBadRequest, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		fmt.Fprintf(w, `<CreateStackResponse xmlns="http://cloudformation.amazonaws.com/doc/2010-05-15/"><CreateStackResult><StackId>%s</StackId></CreateStackResult></CreateStackResponse>`, xmlEscape(aws.ToString(out.StackId)))

	case "UpdateStack":
		_, err := cfn.UpdateStack(r.Context(), &cloudformation.UpdateStackInput{StackName: aws.String(r.Form.Get("StackName"))})
		writeQueryError(w, http.StatusBadRequest, awsErrorCode(err), awsErrorMessage(err))

	case "DeleteStack":
		_, _ = cfn.DeleteStack(r.Context(), &cloudformation.DeleteStackInput{StackName: aws.String(r.Form.Get("StackName"))})
		fmt.Fprint(w, `<DeleteStackResponse xmlns="http://cloudformation.amazonaws.com/doc/2010-05-15/"/>`)

	case "DescribeStackEvents":
		out, _ := cfn.DescribeStackEvents(r.Context(), &cloudformation.DescribeStackEventsInput{StackName: aws.String(r.Form.Get("StackName"))})
		var b strings.Builder
		b.WriteString(`<DescribeStackEventsResponse xmlns="http://cloudformation.amazonaws.com/doc/2010-05-15/"><DescribeStackEventsResult><StackEvents>`)
		for _, ev := range out.StackEvents {
			fmt.Fprintf(&b, `<member><LogicalResourceId>%s</LogicalResourceId><ResourceStatus>%s</ResourceStatus><ResourceStatusReason>%s</ResourceStatusReason></member>`,
				xmlEscape(aws.ToString(ev.LogicalResourceId)), xmlEscape(string(ev.ResourceStatus)), xmlEscape(aws.ToString(ev.ResourceStatusReason)),
			)
		}
		b.WriteString(`</StackEvents></DescribeStackEventsResult></DescribeStackEventsResponse>`)
		_, _ = w.Write([]byte(b.String()))
	default:
		writeQueryError(w, http.StatusBadRequest, "InvalidAction", "unsupported CFN action "+action)
	}
}

func (f *awsHTTPFixture) handleIAM(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	iamFake := &syntheticIAM{env: f.env}
	action := r.Form.Get("Action")
	w.Header().Set("Content-Type", "text/xml")

	switch action {
	case "TagPolicy":
		var tags []iamtypes.Tag
		for idx := 1; r.Form.Has(fmt.Sprintf("Tags.member.%d.Key", idx)); idx++ {
			tags = append(tags, iamtypes.Tag{
				Key:   aws.String(r.Form.Get(fmt.Sprintf("Tags.member.%d.Key", idx))),
				Value: aws.String(r.Form.Get(fmt.Sprintf("Tags.member.%d.Value", idx))),
			})
		}
		_, _ = iamFake.TagPolicy(r.Context(), &iam.TagPolicyInput{
			PolicyArn: aws.String(r.Form.Get("PolicyArn")),
			Tags:      tags,
		})
		fmt.Fprint(w, `<TagPolicyResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"/>`)

	case "GetRole":
		out, _ := iamFake.GetRole(r.Context(), &iam.GetRoleInput{RoleName: aws.String(r.Form.Get("RoleName"))})
		role := out.Role
		var boundaryXML string
		if role.PermissionsBoundary != nil {
			boundaryXML = fmt.Sprintf(`<PermissionsBoundary><PermissionsBoundaryType>Policy</PermissionsBoundaryType><PermissionsBoundaryArn>%s</PermissionsBoundaryArn></PermissionsBoundary>`,
				xmlEscape(aws.ToString(role.PermissionsBoundary.PermissionsBoundaryArn)),
			)
		}
		fmt.Fprintf(w,
			`<GetRoleResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><GetRoleResult><Role><RoleName>%s</RoleName><Arn>%s</Arn><AssumeRolePolicyDocument>%s</AssumeRolePolicyDocument>%s</Role></GetRoleResult></GetRoleResponse>`,
			xmlEscape(aws.ToString(role.RoleName)), xmlEscape(aws.ToString(role.Arn)), xmlEscape(aws.ToString(role.AssumeRolePolicyDocument)), boundaryXML,
		)

	case "SimulatePrincipalPolicy":
		in := &iam.SimulatePrincipalPolicyInput{
			PolicySourceArn: aws.String(r.Form.Get("PolicySourceArn")),
			ActionNames:     parseIndexedForm(r.Form, "ActionNames"),
			ResourceArns:    parseIndexedForm(r.Form, "ResourceArns"),
		}
		if marker := r.Form.Get("Marker"); marker != "" {
			in.Marker = aws.String(marker)
		}
		out, _ := iamFake.SimulatePrincipalPolicy(r.Context(), in)
		var b strings.Builder
		b.WriteString(`<SimulatePrincipalPolicyResponse xmlns="https://iam.amazonaws.com/doc/2010-05-08/"><SimulatePrincipalPolicyResult><EvaluationResults>`)
		for _, res := range out.EvaluationResults {
			fmt.Fprintf(&b, `<member><EvalActionName>%s</EvalActionName><EvalResourceName>%s</EvalResourceName><EvalDecision>%s</EvalDecision></member>`,
				xmlEscape(aws.ToString(res.EvalActionName)), xmlEscape(aws.ToString(res.EvalResourceName)), xmlEscape(string(res.EvalDecision)),
			)
		}
		fmt.Fprintf(&b, `</EvaluationResults><IsTruncated>%s</IsTruncated>`, strconv.FormatBool(out.IsTruncated))
		if aws.ToString(out.Marker) != "" {
			fmt.Fprintf(&b, `<Marker>%s</Marker>`, xmlEscape(aws.ToString(out.Marker)))
		}
		b.WriteString(`</SimulatePrincipalPolicyResult></SimulatePrincipalPolicyResponse>`)
		_, _ = w.Write([]byte(b.String()))
	default:
		writeQueryError(w, http.StatusBadRequest, "InvalidAction", "unsupported IAM action "+action)
	}
}

func (f *awsHTTPFixture) handleCognito(w http.ResponseWriter, r *http.Request) {
	const ct = "application/x-amz-json-1.1"
	target := r.Header.Get("X-Amz-Target")
	_, op, _ := strings.Cut(target, ".")
	body, _ := io.ReadAll(r.Body)
	cog := &syntheticCognito{env: f.env}
	var raw map[string]any
	_ = json.Unmarshal(body, &raw)

	str := func(k string) string { v, _ := raw[k].(string); return v }
	w.Header().Set("Content-Type", ct)

	switch op {
	case "AdminCreateUser":
		out, err := cog.AdminCreateUser(r.Context(), &cognitoidentityprovider.AdminCreateUserInput{
			UserPoolId:    aws.String(str("UserPoolId")),
			Username:      aws.String(str("Username")),
			MessageAction: cognitotypes.MessageActionType(str("MessageAction")),
		})
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		attrs := make([]map[string]string, 0, len(out.User.Attributes))
		for _, a := range out.User.Attributes {
			attrs = append(attrs, map[string]string{"Name": aws.ToString(a.Name), "Value": aws.ToString(a.Value)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"User": map[string]any{"Username": aws.ToString(out.User.Username), "Attributes": attrs}})
	case "AdminEnableUser":
		_, _ = cog.AdminEnableUser(r.Context(), &cognitoidentityprovider.AdminEnableUserInput{UserPoolId: aws.String(str("UserPoolId")), Username: aws.String(str("Username"))})
		_, _ = w.Write([]byte(`{}`))
	case "AdminGetUser":
		out, err := cog.AdminGetUser(r.Context(), &cognitoidentityprovider.AdminGetUserInput{UserPoolId: aws.String(str("UserPoolId")), Username: aws.String(str("Username"))})
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		attrs := make([]map[string]string, 0, len(out.UserAttributes))
		for _, a := range out.UserAttributes {
			attrs = append(attrs, map[string]string{"Name": aws.ToString(a.Name), "Value": aws.ToString(a.Value)})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"Username": aws.ToString(out.Username), "Enabled": out.Enabled, "UserAttributes": attrs})
	case "AdminSetUserPassword":
		_, err := cog.AdminSetUserPassword(r.Context(), &cognitoidentityprovider.AdminSetUserPasswordInput{
			UserPoolId: aws.String(str("UserPoolId")), Username: aws.String(str("Username")), Password: aws.String(str("Password")), Permanent: true,
		})
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case "AdminInitiateAuth":
		params := map[string]string{}
		if rawParams, ok := raw["AuthParameters"].(map[string]any); ok {
			for k, v := range rawParams {
				params[k], _ = v.(string)
			}
		}
		out, err := cog.AdminInitiateAuth(r.Context(), &cognitoidentityprovider.AdminInitiateAuthInput{
			UserPoolId:     aws.String(str("UserPoolId")),
			ClientId:       aws.String(str("ClientId")),
			AuthFlow:       cognitotypes.AuthFlowType(str("AuthFlow")),
			AuthParameters: params,
		})
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"AuthenticationResult": map[string]any{
				"AccessToken": aws.ToString(out.AuthenticationResult.AccessToken),
				"TokenType":   aws.ToString(out.AuthenticationResult.TokenType),
				"ExpiresIn":   out.AuthenticationResult.ExpiresIn,
			},
		})
	case "AdminDisableUser":
		_, _ = cog.AdminDisableUser(r.Context(), &cognitoidentityprovider.AdminDisableUserInput{UserPoolId: aws.String(str("UserPoolId")), Username: aws.String(str("Username"))})
		_, _ = w.Write([]byte(`{}`))
	case "AdminUserGlobalSignOut":
		_, _ = cog.AdminUserGlobalSignOut(r.Context(), &cognitoidentityprovider.AdminUserGlobalSignOutInput{UserPoolId: aws.String(str("UserPoolId")), Username: aws.String(str("Username"))})
		_, _ = w.Write([]byte(`{}`))
	default:
		writeJSONError(w, http.StatusBadRequest, ct, "InvalidOperation", "unsupported Cognito op "+op)
	}
}

func (f *awsHTTPFixture) handleAVP(w http.ResponseWriter, r *http.Request) {
	const ct = "application/x-amz-json-1.0"
	_, op, _ := strings.Cut(r.Header.Get("X-Amz-Target"), ".")
	body, _ := io.ReadAll(r.Body)
	avp := &syntheticAVP{env: f.env}
	var raw map[string]any
	_ = json.Unmarshal(body, &raw)
	str := func(k string) string { v, _ := raw[k].(string); return v }
	w.Header().Set("Content-Type", ct)

	switch op {
	case "ListPolicies":
		out, _ := avp.ListPolicies(r.Context(), &verifiedpermissions.ListPoliciesInput{PolicyStoreId: aws.String(str("policyStoreId"))})
		items := make([]map[string]any, 0, len(out.Policies))
		for _, p := range out.Policies {
			items = append(items, map[string]any{
				"policyStoreId": aws.ToString(p.PolicyStoreId),
				"policyId":      aws.ToString(p.PolicyId),
				"policyType":    string(p.PolicyType),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"policies": items})
	case "CreatePolicy":
		defMap, _ := raw["definition"].(map[string]any)
		staticMap, _ := defMap["static"].(map[string]any)
		stmt, _ := staticMap["statement"].(string)
		desc, _ := staticMap["description"].(string)
		out, err := avp.CreatePolicy(r.Context(), &verifiedpermissions.CreatePolicyInput{
			PolicyStoreId: aws.String(str("policyStoreId")),
			Definition: &avptypes.PolicyDefinitionMemberStatic{
				Value: avptypes.StaticPolicyDefinition{Description: aws.String(desc), Statement: aws.String(stmt)},
			},
		})
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"policyStoreId": aws.ToString(out.PolicyStoreId),
			"policyId":      aws.ToString(out.PolicyId),
			"policyType":    string(out.PolicyType),
		})
	case "DeletePolicy":
		_, err := avp.DeletePolicy(r.Context(), &verifiedpermissions.DeletePolicyInput{
			PolicyStoreId: aws.String(str("policyStoreId")),
			PolicyId:      aws.String(str("policyId")),
		})
		if err != nil {
			writeJSONError(w, http.StatusNotFound, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case "IsAuthorizedWithToken":
		actMap, _ := raw["action"].(map[string]any)
		resMap, _ := raw["resource"].(map[string]any)
		actType, _ := actMap["actionType"].(string)
		actID, _ := actMap["actionId"].(string)
		resType, _ := resMap["entityType"].(string)
		resID, _ := resMap["entityId"].(string)
		out, err := avp.IsAuthorizedWithToken(r.Context(), &verifiedpermissions.IsAuthorizedWithTokenInput{
			PolicyStoreId: aws.String(str("policyStoreId")),
			AccessToken:   aws.String(str("accessToken")),
			Action:        &avptypes.ActionIdentifier{ActionType: aws.String(actType), ActionId: aws.String(actID)},
			Resource:      &avptypes.EntityIdentifier{EntityType: aws.String(resType), EntityId: aws.String(resID)},
		})
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, ct, awsErrorCode(err), awsErrorMessage(err))
			return
		}
		det := make([]map[string]string, 0, len(out.DeterminingPolicies))
		for _, d := range out.DeterminingPolicies {
			det = append(det, map[string]string{"policyId": aws.ToString(d.PolicyId)})
		}
		resp := map[string]any{
			"decision":            string(out.Decision),
			"determiningPolicies": det,
			"errors":              []any{},
		}
		if out.Principal != nil {
			resp["principal"] = map[string]string{
				"entityType": aws.ToString(out.Principal.EntityType),
				"entityId":   aws.ToString(out.Principal.EntityId),
			}
		}
		_ = json.NewEncoder(w).Encode(resp)
	default:
		writeJSONError(w, http.StatusBadRequest, ct, "InvalidOperation", "unsupported AVP op "+op)
	}
}

func (f *awsHTTPFixture) handleLambda(w http.ResponseWriter, r *http.Request) {
	// Path: /2015-03-31/functions/{FunctionName}/invocations
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if len(parts) != 4 || parts[1] != "functions" || parts[3] != "invocations" {
		http.Error(w, "bad lambda path", http.StatusNotFound)
		return
	}
	fnName, _ := url.PathUnescape(parts[2])
	payload, _ := io.ReadAll(r.Body)

	f.mu.Lock()
	fault := f.lambdaFault
	f.mu.Unlock()
	if fault != nil {
		if status, fnErr, outBody, handled := fault(fnName, payload); handled {
			if fnErr != "" {
				w.Header().Set("X-Amz-Function-Error", fnErr)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(outBody)
			return
		}
	}

	out, err := (&syntheticLambda{env: f.env}).Invoke(r.Context(), &lambda.InvokeInput{
		FunctionName: aws.String(fnName),
		Payload:      payload,
	})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if aws.ToString(out.FunctionError) != "" {
		w.Header().Set("X-Amz-Function-Error", aws.ToString(out.FunctionError))
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(int(out.StatusCode))
	_, _ = w.Write(out.Payload)
}

func TestRealSDKClientsEndToEndOverOfflineFixtureHTTP(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	env.IAMPageSize = 2
	fixture, cfg := newAWSHTTPFixture(t, env)

	ident, err := New(cfg, testRun, testAccount, testBucket, testAWSDir)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}

	if err := ident.Create(ctx, []string{"vault-a", "vault-b"}); err != nil {
		t.Fatalf("Create over fixture HTTP failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u1", "vault-a", "search"); err != nil {
		t.Fatalf("u1 vault-a search failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u2", "vault-a", "read"); err != nil {
		t.Fatalf("u2 vault-a read failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u2", "vault-b", "read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected u2 vault-b denied, got %v", err)
	}
	if err := ident.Authorize(ctx, "u3", "vault-b", "search"); err != nil {
		t.Fatalf("u3 vault-b search failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u3", "vault-a", "read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected u3 vault-a denied, got %v", err)
	}

	if err := ident.Probes(ctx); err != nil {
		t.Fatalf("Probes over fixture HTTP failed: %v", err)
	}
	report, ok := ident.LastProbeReport()
	if !ok || !report.Passed {
		t.Fatalf("expected passing probe report, got %+v", report)
	}

	fixture.mu.Lock()
	fixture.lambdaFault = func(_ string, _ []byte) (int, string, []byte, bool) {
		return http.StatusOK, "Unhandled", []byte(`{"errorMessage":"boom"}`), true
	}
	fixture.mu.Unlock()
	if err := ident.Authorize(ctx, "u1", "vault-a", "read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected permission error on Lambda FunctionError header, got %v", err)
	}
	fixture.mu.Lock()
	fixture.lambdaFault = nil
	fixture.mu.Unlock()

	if err := ident.Revoke(ctx, "u2"); err != nil {
		t.Fatalf("Revoke over fixture HTTP failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u2", "vault-a", "read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected revoked u2 denied, got %v", err)
	}
	if err := ident.Authorize(ctx, "u1", "vault-a", "read"); err != nil {
		t.Fatalf("expected shared-vault peer u1 still allowed, got %v", err)
	}

	if err := ident.Close(ctx); err != nil {
		t.Fatalf("Close over fixture HTTP failed: %v", err)
	}
	if err := ident.Close(ctx); err != nil {
		t.Fatalf("idempotent second Close over fixture HTTP failed: %v", err)
	}

	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	for _, svc := range []string{"sts", "s3", "cloudformation", "iam", "cognito-idp", "verifiedpermissions", "lambda"} {
		if fixture.serviceHits[svc] == 0 {
			t.Fatalf("expected real AWS SDK v2 HTTP traffic for service %q", svc)
		}
	}
	if fixture.authHeaders == 0 {
		t.Fatal("expected SigV4 Authorization headers on SDK requests")
	}
	putHdr := fixture.s3Headers["PUT "+ident.NormalZipKey()]
	if putHdr.Get("X-Amz-Expected-Bucket-Owner") != testAccount || putHdr.Get("X-Amz-Tagging") != "RunId="+testRun {
		t.Fatalf("unexpected S3 PutObject wire headers: owner=%q tagging=%q", putHdr.Get("X-Amz-Expected-Bucket-Owner"), putHdr.Get("X-Amz-Tagging"))
	}
	if !slices.Contains(env.CFNDeleteCalls, testRun+"-identity") {
		t.Fatalf("expected CFN stack deleted over wire, got %v", env.CFNDeleteCalls)
	}
}
