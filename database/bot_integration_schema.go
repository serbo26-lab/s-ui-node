package database

import (
	"github.com/alireza0/s-ui/botintegration/storage"
	"github.com/alireza0/s-ui/database/model"
	"gorm.io/gorm"
)

func botIntegrationSchema() []table {
	return []table{
		{"bot_panel_identities", &model.BotPanelIdentity{}, copyRows[model.BotPanelIdentity]},
		{"bot_integrations", &model.BotIntegration{}, copyRows[model.BotIntegration]},
		{"bot_credentials", &model.BotCredential{}, copyRows[model.BotCredential]},
		{"bot_group_profiles", &model.BotGroupProfile{}, copyRows[model.BotGroupProfile]},
		{"bot_integration_groups", &model.BotIntegrationGroup{}, copyRows[model.BotIntegrationGroup]},
		{"bot_subscription_bindings", &model.BotSubscriptionBinding{}, copyRows[model.BotSubscriptionBinding]},
	}
}

func initializeBotIntegrationSchema(tx *gorm.DB) error { return storage.Initialize(tx) }
