package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
)

type nativeGroupNames []string

func (value *nativeGroupNames) String() string { return "existing exact group names" }
func (value *nativeGroupNames) Set(name string) error {
	*value = append(*value, name)
	return nil
}

func botIntegration(args []string) error {
	flags := flag.NewFlagSet("bot-integration", flag.ContinueOnError)
	var groups nativeGroupNames
	flags.Var(&groups, "group", "existing exact group name; repeat for each grant")
	integration := flags.String("integration", "", "existing integration for rotation or revocation")
	output := flags.String("output", "", "new private credential file, never stdout")
	expires := flags.Int64("expires-at", 0, "new integration expiry as Unix seconds; zero has no expiry")
	revoke := flags.Bool("revoke", false, "disable the named integration and all its credentials")
	credential := flags.String("credential", "", "digest reference to revoke only one credential")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || (*revoke && (*integration == "" || *output != "" || len(groups) != 0 || *expires != 0)) {
		return errors.New("invalid bot integration arguments")
	}
	if !*revoke && *output == "" {
		return errors.New("a new private output file is required")
	}
	if *credential != "" && !*revoke {
		return errors.New("a credential reference is only valid for revocation")
	}
	if err := database.InitDB(config.GetDBPath()); err != nil {
		return errors.New("could not initialize integration storage")
	}
	service := botintegration.New(database.GetDB())
	if *revoke {
		return revokeBotCredential(service, *integration, *credential)
	}
	file, err := os.OpenFile(*output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("credential output must be a new writable private file")
	}
	delivered := false
	defer func() {
		_ = file.Close()
		if !delivered {
			_ = os.Remove(*output)
		}
	}()
	issued, err := service.Issue(context.Background(), *integration, groups, *expires)
	if err != nil {
		return errors.New("could not issue integration credential; check exact existing groups and identity")
	}
	defer func() {
		if !delivered {
			// Delivery failure revokes only this new credential, preserving prior
			// rotation credentials and the integration's existing native grants.
			_ = service.RevokeCredential(context.Background(), issued.IntegrationID, issued.CredentialID)
		}
	}()
	if err := json.NewEncoder(file).Encode(issued); err != nil {
		return fmt.Errorf("credential delivery failed for integration %s; inspect its revocation state", issued.IntegrationID)
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("credential persistence failed for integration %s; inspect its revocation state", issued.IntegrationID)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("credential close failed for integration %s; inspect its revocation state", issued.IntegrationID)
	}
	delivered = true
	fmt.Println("bot integration credential written to the private output file")
	return nil
}

func revokeBotCredential(service *botintegration.Service, integration, credential string) error {
	var err error
	if credential != "" {
		err = service.RevokeCredential(context.Background(), integration, credential)
	} else {
		err = service.Revoke(context.Background(), integration)
	}
	if err != nil {
		return errors.New("could not revoke integration")
	}
	fmt.Println("bot integration revoked")
	return nil
}
