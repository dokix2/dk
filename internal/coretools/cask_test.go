package coretools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverCaskChecksSingleGlobalOwner(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, k := range []string{"NVM_DIR", "MISE_DATA_DIR", "BUN_INSTALL", "PNPM_HOME", "NPM_CONFIG_PREFIX", "npm_config_prefix"} {
		t.Setenv(k, "")
	}
	l := Layout{OS: "darwin", Brew: home + "/brew", AlternateBrew: home + "/other", System: home + "/system"}
	cmd, token := "dk-test-deskctl", "desk-cli"
	bin := l.Brew + "/bin"
	t.Setenv("PATH", bin)
	link := bin + "/" + cmd
	alt := l.AlternateBrew + "/bin/" + cmd
	dest := l.Brew + "/Caskroom/" + token + "/2.3.4/" + cmd
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	put := func(path string) {
		t.Helper()
		must(os.MkdirAll(filepath.Dir(path), 0700))
		must(os.WriteFile(path, []byte("#!/bin/sh\necho ran > \"$HOME/launched\"\n"), 0700))
	}
	check := func(reason, version string) {
		t.Helper()
		inv, v := l.DiscoverCask(home, home+"/data", cmd, token)
		if inv.Expected != link || inv.Reason != reason || v != version {
			t.Fatalf("want %s %s, got %+v %s", reason, version, inv, v)
		}
	}
	check("", "")
	t.Setenv("PATH", l.System)
	check("not_on_path", "")
	t.Setenv("PATH", bin)
	put(alt)
	check("different_manager", "")
	must(os.Remove(alt))
	put(link)
	check("different_manager", "")
	must(os.Remove(link))
	must(os.Symlink(dest, link))
	check("invalid_executable", "")
	must(os.Remove(link))
	put(dest)
	check("cask_link_missing", "")
	other := l.Brew + "/Caskroom/unrelated/1.0/" + cmd
	put(other)
	must(os.Symlink(other, link))
	check("unexpected_location", "")
	must(os.Remove(link))
	must(os.Symlink("../Caskroom/"+token+"/2.3.4/"+cmd, link))
	check("", "2.3.4")
	t.Setenv("PATH", l.System)
	check("not_on_path", "")
	t.Setenv("PATH", bin)
	must(os.Symlink(dest, alt))
	check("", "2.3.4")
	put(home + "/.local/bin/" + cmd)
	check("multiple_installations", "")
	must(os.Remove(home + "/.local/bin/" + cmd))
	must(os.Chmod(dest, 0600))
	check("invalid_executable", "")
	must(os.Chmod(dest, 0700))
	must(os.MkdirAll(l.AlternateBrew+"/Caskroom/"+token, 0700))
	check("alternate_installation", "")
	if _, err := os.Stat(home + "/launched"); !os.IsNotExist(err) {
		t.Fatal("discovery executed candidate")
	}
	if inv, _ := l.DiscoverCask(home, home+"/data", "../other", token); inv.Reason != "inspection_failed" {
		t.Fatal(inv)
	}
}
