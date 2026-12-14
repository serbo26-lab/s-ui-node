package botentitlement

import (
	"context"

	"github.com/alireza0/s-ui/botintegration"
	"gorm.io/gorm"
)

// Context is fresh execution evidence, not a price quote or permission to change
// immutable paid terms. Unknown access control requires explicit operator review
// before this subscription can enter a new paid workflow in the bot.
type Context struct {
	SubscriptionID  string        `json:"subscription_id"`
	ProfileID       string        `json:"access_profile_id"`
	ProfileRevision int64         `json:"profile_revision"`
	Kind            string        `json:"kind"`
	Access          DesiredAccess `json:"access"`
}

func (s *Service) Context(ctx context.Context, token, customer, id string) (Context, error) {
	var result Context
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		actor, err := botintegration.Authenticate(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		if err := botintegration.RequireCommand(tx, actor, botintegration.RenewCommand); err != nil {
			return err
		}
		state, err := loadState(tx, actor, customer, id)
		if err != nil {
			return err
		}
		profile, err := botintegration.CurrentProfile(tx, actor, state.binding.ProfileID)
		if err != nil {
			return err
		}
		result = Context{SubscriptionID: id, ProfileID: profile.ID, ProfileRevision: profile.Revision, Kind: state.binding.Kind,
			Access: snapshot(state.client, state.control, state.revision, s.now().Unix())}
		return nil
	})
	return result, err
}
