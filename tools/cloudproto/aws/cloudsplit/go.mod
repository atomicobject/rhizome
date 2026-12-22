module github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit

go 1.27.4

require (
	github.com/atomicobject/rhizome v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/modelbroker v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool v0.0.0
	github.com/aws/aws-sdk-go-v2 v1.51.0
	github.com/aws/aws-sdk-go-v2/config v1.34.1
	github.com/aws/aws-sdk-go-v2/service/dynamodb v1.50.5
	github.com/aws/aws-sdk-go-v2/service/lambda v1.122.0
	github.com/aws/aws-sdk-go-v2/service/s3 v1.119.1
	github.com/beevik/etree v1.8.1
	github.com/crewjam/saml v0.6.3
	github.com/russellhaering/goxmldsig v1.6.1
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/asg017/sqlite-vec-go-bindings v0.1.6 // indirect
	github.com/atomicobject/rhizome/tools/cloudproto/aws/direct v0.0.0 // indirect
	github.com/aws/aws-lambda-go v1.47.0 // indirect
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.0 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.22.1 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.15 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.18 // indirect
	github.com/aws/aws-sdk-go-v2/service/cloudformation v1.89.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ec2 v1.356.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.30 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.19 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/endpoint-discovery v1.11.9 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.18 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.21.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/kms v1.65.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/secretsmanager v1.53.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssm v1.86.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.1 // indirect
	github.com/aws/smithy-go v1.31.0 // indirect
	github.com/bmatcuk/doublestar/v4 v4.6.1 // indirect
	github.com/fxamacker/cbor/v2 v2.10.0 // indirect
	github.com/golang-jwt/jwt/v5 v5.3.1 // indirect
	github.com/jonboulle/clockwork v0.5.0 // indirect
	github.com/kr/text v0.2.0 // indirect
	github.com/mattn/go-sqlite3 v1.14.52 // indirect
	github.com/rogpeppe/go-internal v1.16.0 // indirect
	github.com/x448/float16 v0.8.4 // indirect
	golang.org/x/crypto v0.55.0 // indirect
	golang.org/x/sys v0.47.0 // indirect
	golang.org/x/text v0.41.0 // indirect
)

replace github.com/atomicobject/rhizome => ../../../..

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/modelbroker => ../modelbroker

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/nitropool => ../nitropool

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/direct => ../direct

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation => ../attestation
