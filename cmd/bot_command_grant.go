package cmd

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
)

type commandGrant struct {
	integration, credential, command string
	allowed                          bool
}

func parseCommandGrant(args []string) (commandGrant, error) {
	var result commandGrant
	flags := flag.NewFlagSet("bot-command-grant", flag.ContinueOnError)
	flags.StringVar(&result.integration, "integration", "", "existing integration reference")
	flags.StringVar(&result.credential, "credential-id", "", "exact credential digest; never the token")
	flags.StringVar(&result.command, "command", "", "renew or access_control")
	action := flags.String("action", "", "allow or deny")
	if err := flags.Parse(args); err != nil {
		return result, err
	}
	if flags.NArg() != 0 || !botintegration.ValidReference(result.integration) || len(result.credential) != 64 ||
		(result.command != botintegration.RenewCommand && result.command != botintegration.ControlCommand) || (*action != "allow" && *action != "deny") {
		return result, errors.New("invalid explicit command grant")
	}
	for _, character := range result.credential {
		if !(character >= '0' && character <= '9' || character >= 'a' && character <= 'f') {
			return result, errors.New("invalid credential digest")
		}
	}
	result.allowed = *action == "allow"
	return result, nil
}

func botCommandGrant(args []string) error {
	value, err := parseCommandGrant(args)
	if err != nil {
		return err
	}
	if err := database.InitDB(config.GetDBPath()); err != nil {
		return errors.New("could not initialize command permission storage")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := botintegration.New(database.GetDB()).SetCommandGrant(ctx, value.integration, value.credential, value.command, value.allowed); err != nil {
		return errors.New("command grant rejected; verify the exact active integration and credential")
	}
	fmt.Println("explicit credential command permission saved")
	return nil
}
