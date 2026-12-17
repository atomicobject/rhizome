module github.com/atomicobject/rhizome/tools/cloudproto/aws/managed

go 1.27.4

require (
	github.com/aws/aws-sdk-go-v2 v1.51.0
	github.com/aws/aws-sdk-go-v2/service/cloudformation v1.89.1
	github.com/aws/aws-sdk-go-v2/service/ec2 v1.356.0
	github.com/aws/aws-sdk-go-v2/service/ecr v1.72.1
	github.com/aws/aws-sdk-go-v2/service/ecs v1.109.0
	github.com/aws/aws-sdk-go-v2/service/iam v1.72.1
	github.com/aws/aws-sdk-go-v2/service/lambda v1.122.0
	github.com/aws/aws-sdk-go-v2/service/sts v1.57.1
	github.com/aws/smithy-go v1.31.1
	gopkg.in/yaml.v3 v3.0.1
)

require (
	github.com/aws/aws-sdk-go-v2/aws/protocol/eventstream v1.8.0 // indirect
	github.com/aws/aws-sdk-go-v2/internal/configsources v1.5.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/endpoints/v2 v2.8.18 // indirect
	github.com/aws/aws-sdk-go-v2/internal/v4a v1.5.18 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/accept-encoding v1.13.30 // indirect
	github.com/aws/aws-sdk-go-v2/service/internal/presigned-url v1.14.18 // indirect
)
