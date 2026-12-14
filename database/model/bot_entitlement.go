package model

type BotCredentialCommand struct {
	CredentialID string `gorm:"primaryKey" json:"-"`
	Command      string `gorm:"primaryKey;check:command IN ('renew','access_control')" json:"-"`
}

// Absence is unreviewed, never proof that imported access has no restriction.
type BotAccessControl struct {
	SubscriptionID string `gorm:"primaryKey" json:"-"`
	Known          bool   `gorm:"not null;check:bot_review_valid,known IN (0,1) AND blocked IN (0,1) AND activation_due IN (0,1) AND (blocked=0 OR known=1) AND ((blocked=0 AND blocked_until IS NULL AND reason='') OR (blocked=1 AND reason IN ('operator','antiabuse','account') AND (blocked_until IS NULL OR blocked_until>0))) AND updated_at>0" json:"-"`
	Blocked        bool   `gorm:"not null" json:"-"`
	BlockedUntil   *int64 `json:"-"`
	Reason         string `gorm:"not null" json:"-"`
	ActivationDue  bool   `gorm:"not null" json:"-"`
	UpdatedAt      int64  `gorm:"not null;autoUpdateTime:false" json:"-"`
}

type BotEntitlementOperation struct {
	IntegrationID  string  `gorm:"primaryKey;uniqueIndex:idx_bot_entitlement_order,priority:1" json:"-"`
	OperationID    string  `gorm:"primaryKey" json:"-"`
	OrderRef       *string `gorm:"uniqueIndex:idx_bot_entitlement_order,priority:2" json:"-"`
	CustomerRef    string  `gorm:"not null" json:"-"`
	SubscriptionID string  `gorm:"not null;index" json:"-"`
	Kind           string  `gorm:"not null;check:bot_command_kind,(kind='renew' AND order_ref IS NOT NULL) OR (kind='access_control' AND order_ref IS NULL)" json:"-"`
	CommandJSON    string  `gorm:"not null" json:"-"`
	CommandHash    string  `gorm:"not null;check:length(command_hash)=64" json:"-"`
	CreatedAt      int64   `gorm:"not null;autoCreateTime:false" json:"-"`
}

type BotEntitlementAttempt struct {
	IntegrationID  string `gorm:"primaryKey;uniqueIndex:idx_bot_attempt_identity,priority:1;uniqueIndex:idx_bot_attempt_sequence,priority:1" json:"-"`
	OperationID    string `gorm:"primaryKey;uniqueIndex:idx_bot_attempt_sequence,priority:2" json:"-"`
	AttemptID      string `gorm:"primaryKey;uniqueIndex:idx_bot_attempt_identity,priority:2" json:"-"`
	Sequence       int64  `gorm:"not null;uniqueIndex:idx_bot_attempt_sequence,priority:3;check:sequence > 0" json:"-"`
	RequestJSON    string `gorm:"not null" json:"-"`
	RequestHash    string `gorm:"not null;check:length(request_hash)=64" json:"-"`
	State          string `gorm:"not null;check:bot_decision_valid,before_revision IS NOT NULL AND before_revision>0 AND ((state='committed' AND code='' AND after_revision IS NOT NULL AND after_revision>=before_revision) OR (state='rejected' AND code!='' AND after_revision IS NULL))" json:"-"`
	Code           string `gorm:"not null" json:"-"`
	BeforeRevision *int64 `json:"-"`
	AfterRevision  *int64 `json:"-"`
	CreatedAt      int64  `gorm:"not null;autoCreateTime:false" json:"-"`
}

// Exactly one immutable committed effect exists for each business operation.
type BotEntitlementEffect struct {
	IntegrationID  string `gorm:"primaryKey" json:"-"`
	OperationID    string `gorm:"primaryKey" json:"-"`
	AttemptID      string `gorm:"not null" json:"-"`
	EffectJSON     string `gorm:"not null" json:"-"`
	EffectHash     string `gorm:"not null;check:length(effect_hash)=64" json:"-"`
	WorkGeneration int64  `gorm:"not null;check:work_generation > 0" json:"-"`
	CreatedAt      int64  `gorm:"not null;autoCreateTime:false" json:"-"`
}

// This work applies committed desired state; it never grants another period.
type BotAccessWork struct {
	SubscriptionID string `gorm:"primaryKey" json:"-"`
	Requested      int64  `gorm:"not null;check:typeof(requested)='integer' AND requested > 0" json:"-"`
	Completed      int64  `gorm:"not null;check:completed >= 0 AND completed <= requested" json:"-"`
	InboundsJSON   string `gorm:"not null;check:json_valid(inbounds_json) AND json_type(inbounds_json)='array'" json:"-"`
	Failures       int64  `gorm:"not null;check:failures >= 0" json:"-"`
	NextAttempt    int64  `gorm:"not null;index" json:"-"`
	LastCode       string `gorm:"not null" json:"-"`
}
