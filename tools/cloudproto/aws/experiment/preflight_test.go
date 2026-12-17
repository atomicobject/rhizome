package experiment

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestReadOnlyPreflightAcrossSDKClients(t *testing.T) {
	for _, kind := range []string{"managed", "direct", "bootstrap", "no-arm", "wrong-account"} {
		t.Run(kind, func(t *testing.T) {
			var roles int
			cfg := aws.Config{Region: Region, Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
				return aws.Credentials{AccessKeyID: "fixture", SecretAccessKey: "fixture"}, nil
			})}
			cfg.HTTPClient = &http.Client{Transport: mockTransport(func(r *http.Request) (*http.Response, error) {
				if err := r.ParseForm(); err != nil {
					t.Fatal(err)
				}
				a := r.Form.Get("Action")
				var body string
				switch a {
				case "GetCallerIdentity":
					if r.URL.Host != "sts.us-east-1.amazonaws.com" {
						t.Fatal(r.URL.Host)
					}
					body = "<Arn>arn:aws:iam::000000000000:user/fixture</Arn><Account>000000000000</Account>"
				case "GetRole":
					roles++
					name := r.Form.Get("RoleName")
					svc := "ecs"
					if name == "AWSServiceRoleForECSCompute" {
						svc += "-compute"
					}
					body = "<Role><Arn>arn:aws:iam::000000000000:role/aws-service-role/" + svc + ".amazonaws.com/" + name + "</Arn></Role>"
				case "DescribeInstanceTypes":
					if kind == "wrong-account" {
						t.Fatal("continued with mismatched account")
					}
					body = "<instanceTypeSet><item><instanceType>m6g.large</instanceType><nitroEnclavesSupport>supported</nitroEnclavesSupport><processorInfo><supportedArchitectures><item>arm64</item></supportedArchitectures></processorInfo></item></instanceTypeSet>"
					if kind == "no-arm" {
						body = ""
					}
				case "DescribeInstances":
					if r.Form.Get("IncludeManagedResources") != "true" || r.Form.Get("Filter.1.Value.1") != "subnet-1" {
						t.Fatal("hidden instances")
					}
					body = "<reservationSet><item><instancesSet><item><instanceId>i-1</instanceId></item></instancesSet></item></reservationSet>"
				default:
					t.Fatal("unexpected AWS API", a)
				}
				if !strings.HasPrefix(a, "Describe") {
					body = fmt.Sprintf("<%sResult>%s</%sResult>", a, body, a)
				}
				xml := "<" + a + "Response>" + body + "</" + a + "Response>"
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/xml"}}, Body: io.NopCloser(strings.NewReader(xml))}, nil
			})}
			o := Options{Account: "000000000000", Runtime: "managed", AllowComputeRole: kind == "bootstrap"}
			if kind == "direct" {
				o.Runtime = kind
			}
			if kind == "wrong-account" {
				o.Account = "100000000000"
			}
			_, err := Preflight(t.Context(), cfg, o)
			if kind == "no-arm" || kind == "wrong-account" {
				if err == nil {
					t.Fatal("preflight allowed")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if roles != map[string]int{"managed": 2, "direct": 0, "bootstrap": 1}[kind] {
				t.Fatal(roles)
			}
			count, err := PhysicalHosts(t.Context(), cfg, "subnet-1")
			if err != nil || count != 1 {
				t.Fatal(count, err)
			}
		})
	}
}
