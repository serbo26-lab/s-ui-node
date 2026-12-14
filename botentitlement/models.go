// Package botentitlement applies scoped, immutable business commands to native
// desired access. VPN propagation is durable work after the desired-state commit.
package botentitlement

import (
	"errors"
	"time"

	"github.com/alireza0/s-ui/botintegration"
)

var (
	ErrConflict = errors.New("operation_conflict")
	ErrAttempt  = errors.New("attempt_conflict")
	ErrFinished = errors.New("operation_finished")
)

type RenewalTerms struct {
	Days          int64  `json:"days"`
	QuotaBytes    *int64 `json:"quota_bytes"`
	AutoReset     bool   `json:"auto_reset"`
	ResetDays     *int64 `json:"reset_days"`
	TrafficAction string `json:"traffic_action"`
}

type ControlTerms struct {
	Blocked        bool   `json:"blocked"`
	BlockedUntil   *int64 `json:"blocked_until"`
	Reason         string `json:"reason"`
	RestoreEnabled bool   `json:"restore_enabled"`
}

// Command is the immutable purchased or administrative intention. Execution
// revisions belong to AttemptContext and cannot change these business arguments.
type Command struct {
	Version        string        `json:"contract_version"`
	PanelID        string        `json:"panel_id"`
	OperationID    string        `json:"operation_id"`
	OrderRef       *string       `json:"order_ref,omitempty"`
	CustomerRef    string        `json:"customer_ref"`
	SubscriptionID string        `json:"subscription_id"`
	ProfileID      string        `json:"access_profile_id"`
	Kind           string        `json:"kind"`
	Renew          *RenewalTerms `json:"renew,omitempty"`
	Control        *ControlTerms `json:"access_control,omitempty"`
}

type AttemptContext struct {
	ID               string `json:"attempt_id"`
	PreviousID       string `json:"previous_attempt_id,omitempty"`
	ExpectedRevision int64  `json:"expected_revision"`
	ProfileRevision  *int64 `json:"profile_revision"`
}

type Request struct {
	Command   Command        `json:"command"`
	Execution AttemptContext `json:"execution"`
}

func validRenew(value *RenewalTerms) bool {
	if !(value != nil && value.Days > 0 && (value.QuotaBytes == nil || *value.QuotaBytes > 0) &&
		value.AutoReset == (value.ResetDays != nil) && (value.ResetDays == nil || *value.ResetDays > 0) &&
		(value.QuotaBytes != nil || !value.AutoReset)) {
		return false
	}
	switch {
	case value.QuotaBytes == nil:
		return value.TrafficAction == "unlimited"
	case value.AutoReset:
		return value.TrafficAction == "restart_cycle"
	default:
		return value.TrafficAction == "add_quota"
	}
}

func validControl(value *ControlTerms) bool {
	if value == nil || (value.BlockedUntil != nil && *value.BlockedUntil <= 0) {
		return false
	}
	if !value.Blocked {
		return value.Reason == "" && value.BlockedUntil == nil
	}
	return !value.RestoreEnabled && (value.Reason == "operator" || value.Reason == "antiabuse" || value.Reason == "account")
}

func (value Command) Validate() error {
	for _, id := range []string{value.PanelID, value.OperationID, value.CustomerRef, value.SubscriptionID, value.ProfileID} {
		if !botintegration.ValidReference(id) {
			return botintegration.ErrInput
		}
	}
	if value.Version != "1" {
		return botintegration.ErrInput
	}
	switch value.Kind {
	case botintegration.RenewCommand:
		if value.OrderRef == nil || !botintegration.ValidReference(*value.OrderRef) || value.Control != nil || !validRenew(value.Renew) {
			return botintegration.ErrInput
		}
	case botintegration.ControlCommand:
		if value.OrderRef != nil || value.Renew != nil || !validControl(value.Control) {
			return botintegration.ErrInput
		}
	default:
		return botintegration.ErrInput
	}
	return nil
}

func (value Request) Validate() error {
	if err := value.Command.Validate(); err != nil {
		return err
	}
	if !botintegration.ValidReference(value.Execution.ID) || value.Execution.ExpectedRevision <= 0 ||
		(value.Execution.PreviousID != "" && (!botintegration.ValidReference(value.Execution.PreviousID) || value.Execution.PreviousID == value.Execution.ID)) {
		return botintegration.ErrInput
	}
	if value.Command.Kind == botintegration.RenewCommand {
		if value.Execution.ProfileRevision == nil || *value.Execution.ProfileRevision <= 0 {
			return botintegration.ErrInput
		}
	} else if value.Execution.ProfileRevision != nil {
		return botintegration.ErrInput
	}
	return nil
}

type DesiredAccess struct {
	Revision      int64 `json:"revision"`
	Enabled       bool  `json:"enabled"`
	Expiry        int64 `json:"expiry"`
	Volume        int64 `json:"volume"`
	AutoReset     bool  `json:"auto_reset"`
	ResetDays     int   `json:"reset_days"`
	NextReset     int64 `json:"next_reset"`
	ControlKnown  bool  `json:"control_known"`
	Restricted    bool  `json:"restricted"`
	ActivationDue bool  `json:"activation_due"`
}

type Effect struct {
	Before        DesiredAccess `json:"before"`
	After         DesiredAccess `json:"after"`
	CommittedAt   time.Time     `json:"committed_at"`
	TrafficAction string        `json:"traffic_action"`
}

type AttemptResult struct {
	ID             string    `json:"attempt_id"`
	RequestHash    string    `json:"request_hash"`
	Sequence       int64     `json:"sequence"`
	State          string    `json:"state"`
	Code           string    `json:"code"`
	BeforeRevision *int64    `json:"before_revision"`
	AfterRevision  *int64    `json:"after_revision"`
	CreatedAt      time.Time `json:"created_at"`
}

type Propagation struct {
	LocalState      string `json:"local_state"`
	RemoteState     string `json:"remote_state"`
	CurrentRevision *int64 `json:"current_revision"`
	LastCode        string `json:"last_code"`
}

type Result struct {
	Version        string        `json:"contract_version"`
	PanelID        string        `json:"panel_id"`
	OperationID    string        `json:"operation_id"`
	OrderRef       *string       `json:"order_ref"`
	CustomerRef    string        `json:"customer_ref"`
	SubscriptionID string        `json:"subscription_id"`
	Kind           string        `json:"kind"`
	CommandHash    string        `json:"command_hash"`
	State          string        `json:"operation_state"`
	Attempt        AttemptResult `json:"attempt"`
	Effect         *Effect       `json:"effect"`
	Propagation    Propagation   `json:"propagation"`
}
