// Package nodehost implements the privileged, fixed-operation host boundary.
package nodehost

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
)

const Prefix = "s-ui-host/v1/"

var ownerPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
var slotPattern = regexp.MustCompile(`^[1-9][0-9]*-[a-f0-9]{12}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var errScope = errors.New("invalid host scope")

// Config is installed by the administrator. It is never accepted from SSH stdin.
type Config struct {
	NodeID        uint64 `json:"id"`
	Owner         string `json:"owner"`
	ControlPort   int    `json:"control_port"`
	SSHUID        uint32 `json:"ssh_uid"`
	AuthorizedKey string `json:"authorized_key"`
	BootstrapID   string `json:"bootstrap_id"`
}

func (c Config) Slot() string { return fmt.Sprintf("%d-%s", c.NodeID, c.Owner[:12]) }

func decode(reader io.Reader, value any) error {
	d := json.NewDecoder(io.LimitReader(reader, (1<<20)+1))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected trailing input")
	}
	return nil
}

func (c Config) validate() error {
	if c.NodeID == 0 || !ownerPattern.MatchString(c.Owner) || c.ControlPort < 1024 || c.ControlPort > 65535 ||
		!regexp.MustCompile(`^[a-zA-Z0-9_-]{16,96}$`).MatchString(c.BootstrapID) {
		return errScope
	}
	if len(c.AuthorizedKey) > 1024 || !regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/=]+$`).MatchString(c.AuthorizedKey) {
		return errScope
	}
	return nil
}

// Validate every component rather than following an ancestor symlink as root.
func securePath(path string, directory bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errScope
	}
	if parent := filepath.Dir(path); parent != path {
		if err := securePath(parent, true); err != nil {
			return err
		}
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st.Mode()&(os.ModeSymlink|0022) != 0 || st.IsDir() != directory || (!directory && !st.Mode().IsRegular()) || !rootOwned(st) {
		return fmt.Errorf("unsafe host path %s: %w", path, errScope)
	}
	return nil
}

func loadConfig(executable string) (Config, error) {
	var c Config
	slot := filepath.Base(filepath.Dir(executable))
	if !slotPattern.MatchString(slot) || executable != "/opt/s-ui-nodes/"+slot+"/host" {
		return c, errScope
	}
	if err := securePath(executable, false); err != nil {
		return c, err
	}
	path := "/etc/s-ui-nodes/" + slot + "/host.json"
	if err := securePath(path, false); err != nil {
		return c, err
	}
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	if err = decode(f, &c); err != nil {
		return c, err
	}
	if err = c.validate(); err != nil {
		return c, err
	}
	if c.Slot() != slot {
		return c, errScope
	}
	return c, nil
}
