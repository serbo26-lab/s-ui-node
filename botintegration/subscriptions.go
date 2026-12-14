package botintegration

import (
	"context"
	"errors"

	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

const summaryColumns = `b.id,b.customer_ref,b.profile_id,b.kind,b.label,b.created_at,
  p.name AS profile_name,r.revision,c.enable,c.expiry,c.delay_start`

func ownedSubscriptions(tx *gorm.DB, integration, customer string) *gorm.DB {
	return tx.Table("bot_subscription_bindings b").
		Joins("JOIN clients c ON c.id=b.client_id").
		Joins("JOIN bot_group_profiles p ON p.id=b.profile_id AND p.name=c.\"group\"").
		Joins("JOIN bot_integration_groups g ON g.profile_id=p.id AND g.integration_id=b.integration_id").
		Joins("LEFT JOIN bot_client_revisions r ON r.subscription_id=b.id").
		Where("b.integration_id=? AND b.customer_ref=? AND b.revoked_at IS NULL AND b.retired_at IS NULL", integration, customer)
}

// publicSubURI requires one explicit native public prefix. Request Host, local
// listen ports and last traffic activity cannot establish a public endpoint.
func publicSubURI(tx *gorm.DB) (string, error) {
	var values []model.Setting
	if err := tx.Where("key = ?", "subURI").Order("id").Limit(2).Find(&values).Error; err != nil {
		return "", err
	}
	if len(values) != 1 {
		return "", nil
	}
	return values[0].Value, nil
}

func (s *Service) Subscriptions(ctx context.Context, token, customer string, limit int, cursor string) (SubscriptionPage, error) {
	page := SubscriptionPage{Items: []SubscriptionSummary{}}
	if !referencePattern.MatchString(customer) || limit < 1 || limit > 100 {
		return page, ErrInput
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		integration, err := authorize(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		var identity model.BotPanelIdentity
		if err := tx.First(&identity, byID, 1).Error; err != nil {
			return err
		}
		position, err := decodeSubscriptionCursor(cursor, identity.CursorKey, integration.ID, digest(token), customer, s.now().Unix())
		if err != nil {
			return err
		}
		query := ownedSubscriptions(tx, integration.ID, customer).Select(summaryColumns)
		if position.ID != "" {
			query = query.Where("b.created_at < ? OR (b.created_at=? AND b.id COLLATE BINARY > ?)", position.CreatedAt, position.CreatedAt, position.ID)
		}
		var rows []subscriptionRow
		if err := query.Order("b.created_at DESC").Order("b.id COLLATE BINARY").Limit(limit + 1).Scan(&rows).Error; err != nil {
			return err
		}
		more := len(rows) > limit
		if more {
			rows = rows[:limit]
		}
		for _, row := range rows {
			item, err := summarize(row, s.now().Unix())
			if err != nil {
				return err
			}
			page.Items = append(page.Items, item)
		}
		if more {
			last := rows[len(rows)-1]
			next, err := encodeCursor(cursorPosition{ID: last.ID, CreatedAt: last.CreatedAt, Kind: "subscriptions", Customer: customer,
				Integration: integration.ID, Credential: digest(token), Until: s.now().Unix() + 1800}, identity.CursorKey)
			if err != nil {
				return err
			}
			page.NextCursor = &next
		}
		return nil
	})
	if err != nil {
		return SubscriptionPage{}, err
	}
	return page, nil
}

func (s *Service) Subscription(ctx context.Context, token, customer, id string) (Subscription, error) {
	if !referencePattern.MatchString(customer) || !referencePattern.MatchString(id) {
		return Subscription{}, ErrInput
	}
	var result Subscription
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		integration, err := authorize(tx, token, s.now().Unix())
		if err != nil {
			return err
		}
		var row subscriptionRow
		err = ownedSubscriptions(tx, integration.ID, customer).Select(summaryColumns+`,
		  c.name AS client_name,c.up,c.down,c.volume,c.auto_reset,c.reset_days,c.next_reset`).
			Where("b.id = ?", id).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrUnavailable
		}
		if err != nil {
			return err
		}
		base, err := publicSubURI(tx)
		if err != nil {
			return err
		}
		result, err = detail(row, s.now().Unix(), base)
		return err
	})
	if err != nil {
		return Subscription{}, err
	}
	return result, nil
}
