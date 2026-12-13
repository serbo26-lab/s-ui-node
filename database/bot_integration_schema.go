package database

import "github.com/alireza0/s-ui/database/model"

func botIntegrationSchema() []table {
	return []table{
		{"bot_panel_identities", &model.BotPanelIdentity{}, copyRows[model.BotPanelIdentity]},
		{"bot_integrations", &model.BotIntegration{}, copyRows[model.BotIntegration]},
		{"bot_credentials", &model.BotCredential{}, copyRows[model.BotCredential]},
		{"bot_group_profiles", &model.BotGroupProfile{}, copyRows[model.BotGroupProfile]},
		{"bot_integration_groups", &model.BotIntegrationGroup{}, copyRows[model.BotIntegrationGroup]},
	}
}
