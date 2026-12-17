module github.com/atomicobject/rhizome/tools/cloudproto/aws/experiment

go 1.27.4

require (
	github.com/atomicobject/rhizome v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/direct v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/identity v0.0.0
	github.com/atomicobject/rhizome/tools/cloudproto/aws/managed v0.0.0
	github.com/aws/aws-sdk-go-v2 v1.51.0
	github.com/aws/aws-sdk-go-v2/config v1.34.1
	github.com/aws/aws-sdk-go-v2/service/cloudformation v1.89.1
	github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs v1.95.0
	github.com/aws/aws-sdk-go-v2/service/ec2 v1.356.0
	github.com/aws/aws-sdk-go-v2/service/iam v1.72.1
	github.com/aws/aws-sdk-go-v2/service/s3 v1.119.1
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.1
)

require (
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.0 // indirect
	github.com/aws/aws-sdk-go-v2/credentials v1.22.1 // indirect
	github.com/aws/aws-sdk-go-v2/feature/ec2/imds v1.20.15 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.18 // indirect
	github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider v1.82.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ecr v1.72.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ecs v1.109.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.30 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/checksum v1.11.19 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.18 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/s3shared v1.21.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/kms v1.65.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/lambda v1.122.0 // indirect
	github.com/aws/aws-sdk-go-v2/service/scheduler v1.29.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/signin v1.16.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssm v1.86.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/sso v1.41.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/ssooidc v1.46.1 // indirect
	github.com/aws/aws-sdk-go-v2/service/verifiedpermissions v1.46.1 // indirect
	github.com/aws/smithy-go v1.31.1 // indirect
	github.com/fxamacker/cbor/v2 v2.10.0 // indirect
	github.com/x448/float16 v0.8.4 // indirect
)

replace github.com/atomicobject/rhizome => ../../../..

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/direct => ../direct

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/identity => ../identity

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/managed => ../managed

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation => ../attestation

replace github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets => ../guard_assets
