package migration

import (
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"

	"github.com/alireza0/s-ui/util/common"

	"gorm.io/gorm"
)

// apiSecretLength is the length of the secret that saving an api service
// without one generates.
const apiSecretLength = 32

// migrateTo1612 gives a random secret to every stored api service that has none,
// which is what saving such a service does from now on, and drops the services
// of types sing-box has removed. Without a secret
// sing-box authenticates no call on the service, and the connections it lists
// carry each client's name, which is that client's subscription id.
func migrateTo1612(tx *gorm.DB) error {
	if !tx.Migrator().HasTable("services") {
		return nil
	}
	changed, err := addAPIServiceSecrets(tx)
	if err != nil {
		return err
	}
	if changed > 0 {
		fmt.Printf("api: staged secrets for %d api service(s) that had none\n", changed)
	}
	return dropRemovedServices(tx)
}

// removedServiceTypes are the service types sing-box no longer has: the CCM
// and OCM services went in 1.14.10. A stored one would keep the core from
// starting at all, since sing-box refuses a config with a type it does not know.
var removedServiceTypes = []string{"ccm", "ocm"}

func dropRemovedServices(tx *gorm.DB) error {
	res := tx.Exec("DELETE FROM services WHERE type IN ?", removedServiceTypes)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected > 0 {
		fmt.Printf("services: staged removal of %d ccm/ocm service(s), which sing-box no longer supports\n", res.RowsAffected)
	}
	return nil
}

type serviceRow struct {
	Id      uint
	Options json.RawMessage
}

func addAPIServiceSecrets(tx *gorm.DB) (int, error) {
	var services []serviceRow
	if err := tx.Raw("SELECT id, CAST(options AS BLOB) AS options FROM services WHERE type = ?", "api").Scan(&services).Error; err != nil {
		return 0, err
	}

	changed := 0
	for _, srv := range services {
		options, needsSecret, err := apiOptions(srv.Options)
		if err != nil {
			return 0, fmt.Errorf("api service id %d: %w", srv.Id, err)
		}
		if !needsSecret {
			continue
		}

		generated, err := json.Marshal(common.Random(apiSecretLength))
		if err != nil {
			return 0, err
		}
		options["secret"] = generated

		encoded, err := json.MarshalIndent(options, "", "  ")
		if err != nil {
			return 0, err
		}
		// Passed as bytes and not as a string: the column is a BLOB, and
		// the panel cannot scan a TEXT value back into the model.
		result := tx.Exec("UPDATE services SET options = ? WHERE id = ?", encoded, srv.Id)
		if result.Error != nil {
			return 0, result.Error
		}
		if result.RowsAffected != 1 {
			return 0, fmt.Errorf("api service id %d: incomplete update", srv.Id)
		}
		changed++
	}
	return changed, nil
}

// Missing options and a JSON null represent the old empty option set.
// Do not replace an unrecognizable secret with a generated one.
func apiOptions(raw json.RawMessage) (map[string]json.RawMessage, bool, error) {
	var options map[string]json.RawMessage
	if len(raw) > 0 && (!jsontext.Value(raw).IsValid() || json.Unmarshal(raw, &options) != nil) {
		return nil, false, errors.New("invalid or ambiguous options")
	}
	if options == nil {
		options = make(map[string]json.RawMessage)
	}
	var secret string
	if value, ok := options["secret"]; ok && json.Unmarshal(value, &secret) != nil {
		return nil, false, errors.New("invalid secret type")
	}
	return options, secret == "", nil
}
