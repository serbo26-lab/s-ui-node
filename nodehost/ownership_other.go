//go:build !linux

package nodehost

import "os"
import "context"

func rootOwned(os.FileInfo) bool { return false }

func lockScope(context.Context, Config) (func(), error) { return nil, errScope }
