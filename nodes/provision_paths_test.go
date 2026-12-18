package nodes

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBootstrapExecutableDirectories(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("requires Python 3")
	}
	for _, scenario := range []string{"fresh", "legacy", "foreign-root", "foreign-slot", "foreign-unit", "foreign-sibling", "foreign-file", "symlink", "hardlink", "unsafe-permissions", "wrong-receipt"} {
		t.Run(scenario, func(t *testing.T) {
			code := "__name__='fixture'\n" + prepareExecutablesPython + bootstrapExecutableChecks
			cmd := exec.CommandContext(t.Context(), python, "-I", "-B", "-c", code, scenario)
			cmd.Dir = t.TempDir()
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("executable permissions: %v\n%s", err, output)
			}
		})
	}
}

func TestBootstrapWaitsForAgentExec(t *testing.T) {
	for _, required := range []string{"\nType=exec\n", "TemporaryFileSystem=/opt/s-ui-nodes:ro", "BindReadOnlyPaths=", "systemctl('is-active','--quiet',name)"} {
		if !strings.Contains(liveInstallScript, required) {
			t.Fatalf("missing service launch requirement %s", required)
		}
	}
}

const bootstrapExecutableChecks = `
scenario = sys.argv[1]
owner = 'ab' * 16
slot = '7-' + owner[:12]
marker = '# S-UI managed node 7 owner=' + owner
def mode(path):
    return stat.S_IMODE(path.lstat().st_mode)

for mask in (0o022, 0o027, 0o077):
    os.umask(mask)
    root = Path(str(mask))
    root.mkdir()
    parent, units = root / 'executables', root / 'units'
    units.mkdir()
    folder = parent / slot
    unit = units / ('s-ui-node-' + slot + '.service')
    secret = root / 'credentials'
    secret.mkdir(mode=0o700)
    key = secret / 'key.pem'
    key.write_text('fixture')
    key.chmod(0o600)
    def prepare():
        prepare_executables(parent, units, 7, owner)

    if scenario == 'fresh':
        prepare()
        assert mode(parent) == mode(folder) == 0o700
        assert mode(folder / '.install-owner') == 0o600
        assert mode(parent / '.install-owner') == 0o600
        prepare_executables(parent, units, 8, owner)
        assert mode(parent / ('8-' + owner[:12])) == 0o700
        # First transfer interrupted before the service unit was installed.
        prepare()
        unit.write_text(marker)
        prepare()
        assert mode(parent) == mode(folder) == 0o700
    elif scenario == 'legacy':
        parent.mkdir(mode=0o755)
        folder.mkdir(mode=0o755)
        unit.write_text(marker)
        expected = mode(folder)
        binary = folder / 'agent'
        binary.write_text('fixture')
        binary.chmod(0o755)
        prepare()
        prepare()
        assert mode(parent) == mode(folder) == expected
        assert mode(binary) == 0o755 and binary.read_text() == 'fixture'
    else:
        parent.mkdir(mode=0o700)
        if scenario != 'foreign-root':
            if scenario == 'symlink':
                folder.symlink_to(secret.resolve())
            else:
                folder.mkdir(mode=0o700)
            if scenario != 'foreign-slot':
                unit.write_text(marker if scenario != 'foreign-unit' else marker+'0')
            if scenario == 'foreign-sibling':
                (parent/'other').mkdir()
            if scenario == 'foreign-file':
                (folder/'unrelated').write_text('private')
            if scenario == 'hardlink':
                os.link(key, folder/'agent.next')
            if scenario == 'unsafe-permissions':
                folder.chmod(0o770)
            if scenario == 'wrong-receipt':
                (folder/'.install-owner').write_text(marker+'0')
        snapshot = {p:mode(p) for p in root.rglob('*')}
        try:
            prepare()
        except SystemExit:
            pass
        else:
            raise AssertionError('unsafe path accepted')
        assert snapshot == {p:mode(p) for p in root.rglob('*')}
    assert mode(secret) == 0o700 and mode(key) == 0o600 and key.read_text() == 'fixture'
    assert os.umask(mask) == mask
`
