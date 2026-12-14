package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/alireza0/s-ui/botintegration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/database"
)

func botBinding(args []string) error {
	flags := flag.NewFlagSet("bot-bind", flag.ContinueOnError)
	integration := flags.String("integration", "", "existing integration reference")
	customer := flags.String("customer", "", "confirmed stable bot customer reference; never a username")
	client := flags.Uint64("client-id", 0, "exact existing native client ID")
	kind := flags.String("kind", "", "explicit paid or trial classification")
	label := flags.String("label", "", "public subscription label; defaults to the exact group name")
	revoke := flags.String("revoke", "", "existing binding reference to revoke without disabling VPN")
	output := flags.String("output", "", "new private binding receipt file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *integration == "" || *output == "" || *client > math.MaxInt64 {
		return errors.New("invalid bot binding arguments")
	}
	if (*revoke != "" && (*customer != "" || *client != 0 || *kind != "" || *label != "")) ||
		(*revoke == "" && (*customer == "" || *client == 0 || (*kind != "paid" && *kind != "trial"))) {
		return errors.New("choose explicit enrollment or binding revocation")
	}
	return deliverBindingReceipt(*output, func() (botintegration.BindingReceipt, error) {
		if err := database.InitDB(config.GetDBPath()); err != nil {
			return botintegration.BindingReceipt{}, errors.New("could not initialize binding storage")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		service := botintegration.New(database.GetDB())
		var value botintegration.BindingReceipt
		var err error
		if *revoke != "" {
			value, err = service.RevokeBinding(ctx, *integration, *revoke)
		} else {
			value, err = service.Bind(ctx, botintegration.BindRequest{
				IntegrationID: *integration, CustomerRef: *customer, ClientID: uint(*client), Kind: *kind, Label: *label,
			})
		}
		if err != nil {
			return value, errors.New("binding rejected; verify exact owner, client, existing group grant and prior binding")
		}
		return value, nil
	})
}

func deliverBindingReceipt(path string, action func() (botintegration.BindingReceipt, error)) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errors.New("binding output must be a new writable private file")
	}
	delivered := false
	defer func() {
		_ = file.Close()
		if !delivered {
			_ = os.Remove(path)
		}
	}()
	value, err := action()
	if err != nil {
		return err
	}
	if err := json.NewEncoder(file).Encode(value); err != nil {
		return bindingDeliveryError()
	}
	if err := file.Sync(); err != nil {
		return bindingDeliveryError()
	}
	if err := file.Close(); err != nil {
		return bindingDeliveryError()
	}
	delivered = true
	fmt.Println("bot binding receipt written to the private output file")
	return nil
}

func bindingDeliveryError() error {
	return errors.New("binding may have committed; repeat the identical request with a new private output file")
}
