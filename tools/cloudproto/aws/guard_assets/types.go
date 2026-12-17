package guard

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

const (
	Region               = "us-east-1"
	DefaultScheduleGroup = "default"

	RunTagKey          = "RunId"
	ManagedByTagKey    = "ManagedBy"
	ManagedByTagValue  = "rhizome-cloudproto-aws-guard"
	ExpiresAtTagKey    = "ExpiresAt"
	PurposeTagKey      = "Purpose"
	RehearsalIDTagKey  = "RehearsalId"
	HostReservePurpose = "host-subnet-ip-reservation"
	RehearsalPurpose   = "guard-rehearsal"

	EventAuthSecretEnv    = "EVENT_AUTH_SECRET"
	MinEventAuthSecretLen = 32

	KMSPendingWindowDays     = 7
	DefaultPollInterval      = 5 * time.Second
	DefaultWaitTimeout       = 900 * time.Second
	DefaultLambdaWaitTimeout = 780 * time.Second
	DefaultRehearsalDelay    = 60 * time.Second
	MaxTTLSeconds            = 7200
	MinTTLSeconds            = 60
	MaxTTL                   = MaxTTLSeconds * time.Second
	MinTTL                   = MinTTLSeconds * time.Second
	HostSubnetCIDR           = "10.99.0.0/28"
	TaskSubnetCIDR           = "10.99.1.0/24"
	PublicSubnetCIDR         = "10.99.2.0/28"
	VPCCIDR                  = "10.99.0.0/22"
	HostSubnetReservedIPs    = 9
	HostSubnetFreeIPs        = 2
	LambdaRuntime            = "provided.al2023"
	LambdaHandler            = "bootstrap"
	LambdaTimeoutSeconds     = 900
	LambdaMemoryMB           = 256
	ExpiryScheduleExpression = "rate(20 minutes)"
)

var (
	NetworkKeys               = []string{"HostSubnet", "TaskSubnet", "SecurityGroup", "VpcId"}
	DefaultServiceLinkedRoles = []string{"AWSServiceRoleForECS"}
	PrimaryWorkloadSuffixes   = []string{"issuer", "managed", "direct", "rehearsal"}
	SecondaryWorkloadSuffixes = []string{"identity"}

	ECSManagedEC2TagKeys = []string{
		"aws:ecs:clusterName",
		"aws:ecs:capacityProvider",
		"aws:ecs:managedBy",
		"AmazonECSManaged",
	}

	ReservedECSCapacityProviders = map[string]struct{}{
		"FARGATE":      {},
		"FARGATE_SPOT": {},
	}

	ActiveCFNStatuses = []cfntypes.StackStatus{
		cfntypes.StackStatusCreateInProgress,
		cfntypes.StackStatusCreateFailed,
		cfntypes.StackStatusCreateComplete,
		cfntypes.StackStatusRollbackInProgress,
		cfntypes.StackStatusRollbackFailed,
		cfntypes.StackStatusRollbackComplete,
		cfntypes.StackStatusDeleteInProgress,
		cfntypes.StackStatusDeleteFailed,
		cfntypes.StackStatusUpdateInProgress,
		cfntypes.StackStatusUpdateCompleteCleanupInProgress,
		cfntypes.StackStatusUpdateComplete,
		cfntypes.StackStatusUpdateFailed,
		cfntypes.StackStatusUpdateRollbackInProgress,
		cfntypes.StackStatusUpdateRollbackFailed,
		cfntypes.StackStatusUpdateRollbackCompleteCleanupInProgress,
		cfntypes.StackStatusUpdateRollbackComplete,
		cfntypes.StackStatusReviewInProgress,
		cfntypes.StackStatusImportInProgress,
		cfntypes.StackStatusImportComplete,
		cfntypes.StackStatusImportRollbackInProgress,
		cfntypes.StackStatusImportRollbackFailed,
		cfntypes.StackStatusImportRollbackComplete,
	}
)

var (
	ErrGuard               = errors.New("guard error")
	ErrAccountVerification = errors.New("account verification error")
	ErrGuardState          = errors.New("guard state error")
	ErrPrerequisite        = errors.New("prerequisite error")
	ErrNetworkInvariant    = errors.New("network invariant error")
	ErrRehearsal           = errors.New("rehearsal error")
	ErrResidualResources   = errors.New("residual resources error")
)

type typedError struct {
	kind    error
	message string
	cause   error
}

func (e *typedError) Error() string {
	return e.message
}

func (e *typedError) Unwrap() []error {
	out := make([]error, 0, 3)
	out = append(out, ErrGuard)
	if e.kind != nil && e.kind != ErrGuard {
		out = append(out, e.kind)
	}
	if e.cause != nil {
		out = append(out, e.cause)
	}
	return out
}

func newGuardError(msg string) error {
	return &typedError{kind: ErrGuard, message: msg}
}

func newTypedError(kind error, msg string) error {
	return &typedError{kind: kind, message: msg}
}

func wrapGuardError(kind error, msg string, cause error) error {
	return &typedError{kind: kind, message: fmt.Sprintf("%s: %v", msg, cause), cause: cause}
}

type ResidualResourcesError struct {
	Message   string
	Report    *CleanupReport
	Inventory *InventoryReport
}

func (e *ResidualResourcesError) Error() string {
	return e.Message
}

func (e *ResidualResourcesError) Unwrap() []error {
	return []error{ErrGuard, ErrResidualResources}
}

type OwnershipStatus string

const (
	OwnershipOwned     OwnershipStatus = "owned"
	OwnershipMissing   OwnershipStatus = "missing"
	OwnershipForeign   OwnershipStatus = "foreign"
	OwnershipAmbiguous OwnershipStatus = "ambiguous"
)

type CallerIdentity struct {
	Account string `json:"account"`
	ARN     string `json:"arn"`
	UserID  string `json:"user_id"`
	Region  string `json:"region"`
}

type ResidualResource struct {
	Service    string `json:"service"`
	Kind       string `json:"kind"`
	Identifier string `json:"identifier"`
	State      string `json:"state"`
	Detail     string `json:"detail"`
}

type PendingDeletion struct {
	Service      string `json:"service"`
	Kind         string `json:"kind"`
	Identifier   string `json:"identifier"`
	ARN          string `json:"arn"`
	State        string `json:"state"`
	DeletionDate string `json:"deletion_date"`
}

type InventoryReport struct {
	Run              string             `json:"run"`
	Account          string             `json:"account"`
	Region           string             `json:"region"`
	CheckedAt        string             `json:"checked_at"`
	ExcludeGuard     bool               `json:"exclude_guard"`
	Residual         []ResidualResource `json:"residual"`
	PendingDeletions []PendingDeletion  `json:"pending_deletions"`
}

func (r InventoryReport) IsClean() bool {
	return len(r.Residual) == 0
}

func (r InventoryReport) MarshalJSON() ([]byte, error) {
	residual := r.Residual
	if residual == nil {
		residual = []ResidualResource{}
	}
	pending := r.PendingDeletions
	if pending == nil {
		pending = []PendingDeletion{}
	}
	return json.Marshal(struct {
		Run              string             `json:"run"`
		Account          string             `json:"account"`
		Region           string             `json:"region"`
		CheckedAt        string             `json:"checked_at"`
		ExcludeGuard     bool               `json:"exclude_guard"`
		IsClean          bool               `json:"is_clean"`
		Residual         []ResidualResource `json:"residual"`
		PendingDeletions []PendingDeletion  `json:"pending_deletions"`
	}{
		Run:              r.Run,
		Account:          r.Account,
		Region:           r.Region,
		CheckedAt:        r.CheckedAt,
		ExcludeGuard:     r.ExcludeGuard,
		IsClean:          r.IsClean(),
		Residual:         residual,
		PendingDeletions: pending,
	})
}

type CleanupReport struct {
	Run             string          `json:"run"`
	Account         string          `json:"account"`
	Region          string          `json:"region"`
	VerifiedAccount string          `json:"verified_account"`
	KeepGuard       bool            `json:"keep_guard"`
	GuardRemoved    bool            `json:"guard_removed"`
	Actions         []string        `json:"actions"`
	Errors          []string        `json:"errors"`
	Inventory       InventoryReport `json:"inventory"`
}

func (r CleanupReport) Residual() []ResidualResource {
	return r.Inventory.Residual
}

func (r CleanupReport) PendingDeletions() []PendingDeletion {
	return r.Inventory.PendingDeletions
}

func (r CleanupReport) IsClean() bool {
	return r.Inventory.IsClean() && len(r.Errors) == 0
}

func (r CleanupReport) MarshalJSON() ([]byte, error) {
	actions := r.Actions
	if actions == nil {
		actions = []string{}
	}
	errs := r.Errors
	if errs == nil {
		errs = []string{}
	}
	return json.Marshal(struct {
		Run             string          `json:"run"`
		Account         string          `json:"account"`
		Region          string          `json:"region"`
		VerifiedAccount string          `json:"verified_account"`
		KeepGuard       bool            `json:"keep_guard"`
		GuardRemoved    bool            `json:"guard_removed"`
		IsClean         bool            `json:"is_clean"`
		Actions         []string        `json:"actions"`
		Errors          []string        `json:"errors"`
		Inventory       InventoryReport `json:"inventory"`
	}{
		Run:             r.Run,
		Account:         r.Account,
		Region:          r.Region,
		VerifiedAccount: r.VerifiedAccount,
		KeepGuard:       r.KeepGuard,
		GuardRemoved:    r.GuardRemoved,
		IsClean:         r.IsClean(),
		Actions:         actions,
		Errors:          errs,
		Inventory:       r.Inventory,
	})
}

type GuardInstallation struct {
	Run                string `json:"run"`
	Account            string `json:"account"`
	Region             string `json:"region"`
	StackName          string `json:"stack_name"`
	LambdaName         string `json:"lambda_name"`
	LambdaARN          string `json:"lambda_arn"`
	ScheduleName       string `json:"schedule_name"`
	ScheduleExpression string `json:"schedule_expression"`
	DeadlineUTC        string `json:"deadline_utc"`
	CleanupRoleARN     string `json:"cleanup_role_arn"`
	SchedulerRoleARN   string `json:"scheduler_role_arn"`
	BoundaryARN        string `json:"boundary_arn"`
	LogGroupName       string `json:"log_group_name"`
}

type NetworkDetails struct {
	StackName          string   `json:"stack_name"`
	AvailabilityZone   string   `json:"availability_zone"`
	VPCCIDR            string   `json:"vpc_cidr"`
	HostSubnetCIDR     string   `json:"host_subnet_cidr"`
	TaskSubnetCIDR     string   `json:"task_subnet_cidr"`
	PublicSubnetID     string   `json:"public_subnet_id"`
	NatGatewayID       string   `json:"nat_gateway_id"`
	NatEIPAllocationID string   `json:"nat_eip_allocation_id"`
	S3EndpointID       string   `json:"s3_endpoint_id"`
	ReservedENIIDs     []string `json:"reserved_eni_ids"`
	HostSubnetFreeIPs  int      `json:"host_subnet_free_ips"`
}

type CreatedInfrastructure struct {
	Bucket  string            `json:"bucket"`
	Network map[string]string `json:"network"`
	Details NetworkDetails    `json:"details"`
}

type RehearsalReport struct {
	Run               string          `json:"run"`
	Account           string          `json:"account"`
	Region            string          `json:"region"`
	RehearsalStack    string          `json:"rehearsal_stack"`
	RehearsalBucket   string          `json:"rehearsal_bucket"`
	RehearsalKeyID    string          `json:"rehearsal_key_id"`
	RehearsalENIID    string          `json:"rehearsal_eni_id"`
	RehearsalSchedule string          `json:"rehearsal_schedule"`
	FirstInventory    InventoryReport `json:"first_inventory"`
	RepeatCleanup     CleanupReport   `json:"repeat_cleanup"`
	GuardStillArmed   bool            `json:"guard_still_armed"`
}

func (r RehearsalReport) PendingDeletions() []PendingDeletion {
	return r.RepeatCleanup.PendingDeletions()
}

type ReservationResult struct {
	Retired string `json:"retired"`
}

func GuardStackName(run string) string               { return run + "-guard" }
func NetworkStackName(run string) string             { return run + "-network" }
func RehearsalStackName(run string) string           { return run + "-rehearsal" }
func CleanupLambdaName(run string) string            { return run + "-expiry-cleanup" }
func ExpiryScheduleName(run string) string           { return run + "-expiry-cleanup" }
func RehearsalScheduleName(run string) string        { return run + "-expiry-rehearsal" }
func RehearsalAliasName(run string) string           { return "alias/" + run + "-rehearsal" }
func CleanupLogGroupName(run string) string          { return "/aws/lambda/" + run + "-expiry-cleanup" }
func GuardBoundaryName(run string) string            { return run + "-guard-boundary" }
func CleanupRoleName(run string) string              { return run + "-expiry-cleanup-role" }
func SchedulerRoleName(run string) string            { return run + "-expiry-scheduler-role" }
func WorkBucketName(run, account string) string      { return run + "-" + account + "-work" }
func RehearsalBucketName(run, account string) string { return run + "-" + account + "-rehearsal" }

func ExpectedCleanupLambdaARN(account, run string) string {
	return fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s", Region, account, CleanupLambdaName(run))
}

func ExpectedCleanupRoleARN(account, run string) string {
	return fmt.Sprintf("arn:aws:iam::%s:role/%s", account, CleanupRoleName(run))
}

func ExpectedSchedulerRoleARN(account, run string) string {
	return fmt.Sprintf("arn:aws:iam::%s:role/%s", account, SchedulerRoleName(run))
}

func ExpectedGuardBoundaryARN(account, run string) string {
	return fmt.Sprintf("arn:aws:iam::%s:policy/%s", account, GuardBoundaryName(run))
}

func ExpectedDefaultScheduleGroupARN(account string) string {
	return fmt.Sprintf("arn:aws:scheduler:%s:%s:schedule-group/%s", Region, account, DefaultScheduleGroup)
}
