package cmd

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime/debug"

	"github.com/alireza0/s-ui/cmd/migration"
	"github.com/alireza0/s-ui/config"
	"github.com/alireza0/s-ui/nodes"
)

func ParseCmd() {
	var showVersion bool
	flag.BoolVar(&showVersion, "v", false, "show version")

	adminCmd := flag.NewFlagSet("admin", flag.ExitOnError)
	settingCmd := flag.NewFlagSet("setting", flag.ExitOnError)
	backupCmd := flag.NewFlagSet("backup", flag.ExitOnError)

	var username string
	var password string
	var passwordStdin bool
	var port int
	var path string
	var subPort int
	var subPath string
	var domain string
	var certFile string
	var keyFile string
	var clearCert bool
	var reset bool
	var assumeYes bool
	var show bool
	var output string
	var exclude string
	backupCmd.StringVar(&output, "output", "", "backup output file path (use - for stdout)")
	backupCmd.StringVar(&exclude, "exclude", "", "comma-separated tables to exclude: changes,stats")
	settingCmd.BoolVar(&reset, "reset", false, "reset all settings")
	settingCmd.BoolVar(&show, "show", false, "show current settings")
	settingCmd.IntVar(&port, "port", 0, "set panel port")
	settingCmd.StringVar(&path, "path", "", "set panel path")
	settingCmd.StringVar(&domain, "domain", "", "set panel domain")
	settingCmd.StringVar(&certFile, "certFile", "", "set panel cert file path")
	settingCmd.StringVar(&keyFile, "keyFile", "", "set panel key file path")
	settingCmd.BoolVar(&clearCert, "clearCert", false, "clear the panel cert and key paths, to serve HTTP")
	settingCmd.IntVar(&subPort, "subPort", 0, "set sub port")
	settingCmd.StringVar(&subPath, "subPath", "", "set sub path")

	adminCmd.BoolVar(&show, "show", false, "show first admin credentials")
	adminCmd.BoolVar(&reset, "reset", false, "reset first admin credentials")
	adminCmd.BoolVar(&assumeYes, "yes", false, "skip the confirmation prompt for -reset")
	adminCmd.StringVar(&username, "username", "", "set login username")
	adminCmd.BoolVar(&passwordStdin, "password-stdin", false, "read the new password from stdin")
	adminCmd.StringVar(&password, "password", "", "set login password")

	oldUsage := flag.Usage
	flag.Usage = func() {
		oldUsage()
		fmt.Println()
		fmt.Println("Commands:")
		fmt.Println("    admin          set/reset/show first admin credentials")
		fmt.Println("    uri            Show panel URI")
		fmt.Println("    migrate        migrate from an older version")
		fmt.Println("    setting        set/reset/show settings")
		fmt.Println("    healthcheck    exit 0 if the panel is listening on its configured port")
		fmt.Println("    backup         create a database backup")
		fmt.Println("    verify-agents  validate the adjacent release agent bundle")
		fmt.Println()
		adminCmd.Usage()
		fmt.Println()
		settingCmd.Usage()
		fmt.Println()
		backupCmd.Usage()
	}

	flag.Parse()
	if showVersion {
		fmt.Println("S-UI Panel\t", config.GetVersion())
		if core := linkedCoreVersion(); core != "" {
			fmt.Println("Sing-Box\t", core)
		}
		return
	}

	switch os.Args[1] {
	case "admin":
		err := adminCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		switch {
		case show:
			showAdmin()
		case reset:
			resetAdmin(assumeYes)
		default:
			if passwordStdin {
				if password != "" {
					fmt.Fprintln(os.Stderr, "choose either -password or -password-stdin")
					os.Exit(1)
				}
				password, err = readAdminPassword(bufio.NewScanner(os.Stdin))
				exitOnUpdateError(err)
			}
			exitOnUpdateError(updateAdmin(username, password))
			if !passwordStdin {
				showAdmin()
			}
		}

	case "uri":
		getPanelURI()

	case "verify-agents":
		executable, err := os.Executable()
		exitOnUpdateError(err)
		exitOnUpdateError(nodes.ValidatePackagedAgents(filepath.Join(filepath.Dir(executable), "agents"), linkedCoreVersion()))

	case "healthcheck":
		healthCheck()

	case "migrate":
		if err := migration.MigrateDb(); err != nil {
			fmt.Println("Migration failed:", err)
			os.Exit(1)
		}

	case "setting":
		err := settingCmd.Parse(os.Args[2:])
		if err != nil {
			fmt.Println(err)
			return
		}
		switch {
		case show:
			showSetting()
		case reset:
			resetSetting()
		default:
			exitOnUpdateError(updateSetting(port, path, domain, certFile, keyFile, clearCert, subPort, subPath))
			showSetting()
		}

	case "backup":
		exitOnUpdateError(backupCmd.Parse(os.Args[2:]))
		if backupCmd.NArg() != 0 {
			exitOnUpdateError(fmt.Errorf("backup: unexpected argument %q", backupCmd.Arg(0)))
		}
		if err := backupDb(output, exclude); err != nil {
			exitOnUpdateError(fmt.Errorf("backup failed: %w", err))
		}
	default:
		fmt.Println("Invalid subcommands")
		flag.Usage()
	}
}

func exitOnUpdateError(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func linkedCoreVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	for _, dep := range info.Deps {
		if dep.Path == "github.com/sagernet/sing-box" {
			if dep.Replace != nil {
				return dep.Replace.Version
			}
			return dep.Version
		}
	}
	return ""
}
