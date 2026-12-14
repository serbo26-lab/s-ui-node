package botentitlement

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/database/model"
)

func TestRenewalCommitsOnceAndPreservesNativeIdentity(t *testing.T) {
	f := nativeFixture(t)
	f.control(t, "review", ControlTerms{})
	before := f.client(t)
	request := f.request(t, "renew-one")
	result := f.execute(t, request)
	after := f.client(t)
	expected := before
	expected.Expiry += 30 * 86400
	expected.Volume += 200
	expected.NodeGeneration++
	if !reflect.DeepEqual(expected, after) || result.State != "committed" || result.Effect == nil || result.Effect.After.Expiry != after.Expiry {
		t.Fatal("renewal changed native identity, metadata, counters or purchased terms")
	}
	if result.Propagation.LocalState != "pending" || result.Propagation.RemoteState != "not_required" {
		t.Fatal("desired SQL commit was mistaken for physical delivery")
	}
	for range 3 {
		replay := f.execute(t, request)
		if !reflect.DeepEqual(result, replay) || !reflect.DeepEqual(after, f.client(t)) {
			t.Fatal("identical retry reapplied or changed its receipt")
		}
	}
	lookup, err := f.service.Lookup(context.Background(), f.credential.Token, "customer-one", request.Command.OperationID, "")
	if err != nil || !reflect.DeepEqual(result, lookup) {
		t.Fatal("lost response cannot be recovered from the journal")
	}
}

func TestRenewalFailuresRollbackTheEntireDecision(t *testing.T) {
	f := nativeFixture(t)
	before := f.client(t)
	if err := f.db.Exec(`CREATE TRIGGER reject_effect BEFORE INSERT ON bot_entitlement_effects BEGIN SELECT RAISE(ABORT,'injected effect failure'); END`).Error; err != nil {
		t.Fatal(err)
	}
	request := f.request(t, "rollback")
	if _, err := f.service.Execute(context.Background(), f.credential.Token, request); err == nil {
		t.Fatal("injected durable-result failure was ignored")
	}
	if !reflect.DeepEqual(before, f.client(t)) {
		t.Fatal("failed decision leaked an access change")
	}
	for _, table := range []string{"bot_entitlement_operations", "bot_entitlement_attempts", "bot_entitlement_effects", "bot_access_works", "bot_access_controls"} {
		var count int64
		if err := f.db.Table(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatal("failed decision left a partial journal, access review or work item")
		}
	}
	if err := f.db.Exec("DROP TRIGGER reject_effect").Error; err != nil {
		t.Fatal(err)
	}
	if f.execute(t, request).State != "committed" {
		t.Fatal("rolled-back request cannot safely retry")
	}
}

func TestConcurrentRenewalsRequireReviewedRevisionRetryAndCreditBothPeriods(t *testing.T) {
	f := nativeFixture(t)
	first, second := f.request(t, "one"), f.request(t, "two")
	before := f.client(t)
	var results [2]Result
	var failures [2]error
	var group sync.WaitGroup
	for index, request := range []Request{first, second} {
		group.Go(func() {
			results[index], failures[index] = f.service.Execute(context.Background(), f.credential.Token, request)
		})
	}
	group.Wait()
	if failures[0] != nil || failures[1] != nil {
		t.Fatal("serialized native decisions failed")
	}
	rejected := 0
	if results[0].State == "committed" {
		rejected = 1
	}
	if results[rejected].Attempt.Code != "revision_conflict" || results[1-rejected].State != "committed" {
		t.Fatal("concurrent stale execution fence was accepted")
	}
	request := []Request{first, second}[rejected]
	request.Execution.PreviousID = request.Execution.ID
	request.Execution.ID = "reviewed-retry"
	request.Execution.ExpectedRevision = f.revision(t)
	result := f.execute(t, request)
	if result.State != "committed" || result.Attempt.Sequence != 2 || f.client(t).Expiry != before.Expiry+60*86400 {
		t.Fatal("reviewed retry lost a paid period or changed its business identity")
	}
	old, err := f.service.Lookup(context.Background(), f.credential.Token, "customer-one", request.Command.OperationID, request.Execution.PreviousID)
	if err != nil || old.State != "committed" || old.Attempt.State != "rejected" || old.Effect == nil {
		t.Fatal("historical rejection was rewritten instead of preserving the aggregate result")
	}
}

func TestImmutableOperationOrderAndAttemptIdentities(t *testing.T) {
	f := nativeFixture(t)
	original := f.request(t, "immutable")
	f.execute(t, original)
	changed := original
	changed.Execution.ExpectedRevision++
	if _, err := f.service.Execute(context.Background(), f.credential.Token, changed); !errors.Is(err, ErrAttempt) {
		t.Fatal("same attempt accepted different execution arguments")
	}
	changed = f.request(t, "different")
	changed.Command.OrderRef = original.Command.OrderRef
	if _, err := f.service.Execute(context.Background(), f.credential.Token, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("one order created another business operation")
	}
	changed = f.request(t, "immutable")
	changed.Command.Renew.Days++
	if _, err := f.service.Execute(context.Background(), f.credential.Token, changed); !errors.Is(err, ErrConflict) {
		t.Fatal("paid terms changed under an existing operation")
	}
	changed = original
	changed.Execution.ID = "new-attempt"
	changed.Execution.PreviousID = original.Execution.ID
	if _, err := f.service.Execute(context.Background(), f.credential.Token, changed); !errors.Is(err, ErrFinished) {
		t.Fatal("committed operation accepted a new execution attempt")
	}
}

func TestCredentialReadPermissionDoesNotAuthorizeCommandsOrSurviveRevocation(t *testing.T) {
	f := nativeFixture(t)
	rotated, err := f.reads.Issue(context.Background(), f.credential.IntegrationID, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	request := f.request(t, "permission")
	if _, err := f.service.Execute(context.Background(), rotated.Token, request); !errors.Is(err, botintegration.ErrCommandDenied) {
		t.Fatal("rotation copied write permission")
	}
	f.execute(t, request)
	if err := f.reads.SetCommandGrant(context.Background(), f.credential.IntegrationID, f.credential.CredentialID, botintegration.RenewCommand, false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Lookup(context.Background(), f.credential.Token, "customer-one", request.Command.OperationID, ""); !errors.Is(err, botintegration.ErrCommandDenied) {
		t.Fatal("revoked command grant still recovers receipts")
	}
}

func TestUnknownAndForeignReceiptOwnersAreIndistinguishable(t *testing.T) {
	f := nativeFixture(t)
	request := f.request(t, "owner")
	f.execute(t, request)
	for _, item := range []struct{ customer, operation string }{{"customer-two", request.Command.OperationID}, {"customer-one", "unknown"}} {
		if _, err := f.service.Lookup(context.Background(), f.credential.Token, item.customer, item.operation, ""); !errors.Is(err, botintegration.ErrUnavailable) {
			t.Fatal("foreign receipt exposed ownership or native access")
		}
	}
	if err := f.db.Delete(&model.Client{}, 1).Error; err != nil {
		t.Fatal(err)
	}
	result, err := f.service.Lookup(context.Background(), f.credential.Token, "customer-one", request.Command.OperationID, "")
	if err != nil || result.State != "committed" || result.Propagation.LocalState != "unavailable" {
		t.Fatal("native retirement erased the immutable financial receipt")
	}
}
