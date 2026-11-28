package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func updateFixture(t *testing.T, relative string, receipt bool) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), relative)
	if err := os.MkdirAll(filepath.Dir(binary), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(binary, []byte("old findo binary\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if receipt {
		data, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		body := fmt.Sprintf("findo-install-v1\nchannel=github\nrepository=ygcaicn/findo\nsha256=%x\n", digest)
		if err := os.WriteFile(filepath.Join(filepath.Dir(binary), installReceiptName), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return binary
}

func TestDetectInstallChannel(t *testing.T) {
	for _, test := range []struct {
		name, path, kind string
		receipt          bool
	}{
		{"curl", "bin/findo", "github", true},
		{"source or manual", "bin/findo", "manual", false},
		{"brew", "Cellar/findo/0.8.1/bin/findo", "brew", false},
		{"brew takes precedence", "Cellar/findo/0.8.1/bin/findo", "brew", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			binary := updateFixture(t, test.path, test.receipt)
			channel, err := detectInstallChannel(binary)
			if err != nil || channel.kind != test.kind {
				t.Fatalf("channel=%+v err=%v", channel, err)
			}
		})
	}
	binary := updateFixture(t, "bin with spaces/findo", true)
	alias := filepath.Join(t.TempDir(), "findo")
	if err := os.Symlink(binary, alias); err != nil {
		t.Fatal(err)
	}
	channel, err := detectInstallChannel(alias)
	if err != nil || channel.kind != "github" {
		t.Fatalf("symlink channel=%+v err=%v", channel, err)
	}
	if err := os.WriteFile(binary, []byte("source build replacing curl installation"), 0755); err != nil {
		t.Fatal(err)
	}
	channel, err = detectInstallChannel(binary)
	if err != nil || channel.kind != "manual" {
		t.Fatalf("stale receipt authorized an update: %+v %v", channel, err)
	}
}

func TestUnmanagedUpdateNeverUsesNetwork(t *testing.T) {
	for _, path := range []string{"bin/findo", "Cellar/findo/0.8.1/bin/findo"} {
		t.Run(path, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
			defer server.Close()
			updater := selfUpdater{executable: updateFixture(t, path, false), currentVersion: "0.8.1", apiBase: server.URL, downloadBase: server.URL, client: server.Client()}
			var out bytes.Buffer
			if err := updater.update(context.Background(), &out); err != nil || requests.Load() != 0 {
				t.Fatalf("unexpected network/update: err=%v requests=%d", err, requests.Load())
			}
			want := "make install"
			if strings.Contains(path, "Cellar") {
				want = "brew update && brew upgrade ygcaicn/findo/findo"
			}
			if !strings.Contains(out.String(), want) {
				t.Fatalf("missing channel guidance: %s", out.String())
			}
		})
	}
}

func TestCurlUpdateVerifiesAndRunsPinnedInstaller(t *testing.T) {
	binary := updateFixture(t, "installation with spaces/findo", true)
	installer := []byte(`#!/bin/sh
set -eu
[ "$FINDO_VERSION" = v0.8.2 ]
[ "$FINDO_REPOSITORY" = ygcaicn/findo ]
printf 'updated findo binary\n' > "$FINDO_INSTALL_DIR/findo"
`)
	digest := sha256.Sum256(installer)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/ygcaicn/findo/releases/latest":
			fmt.Fprint(w, `{"tag_name":"v0.8.2","draft":false,"prerelease":false}`)
		case "/ygcaicn/findo/releases/download/v0.8.2/SHA256SUMS":
			fmt.Fprintf(w, "%x  install.sh\n", digest)
		case "/ygcaicn/findo/releases/download/v0.8.2/install.sh":
			_, _ = w.Write(installer)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	// Environment overrides must not redirect a managed update to another path.
	t.Setenv("FINDO_VERSION", "v99.0.0")
	t.Setenv("FINDO_REPOSITORY", "other/repository")
	t.Setenv("FINDO_INSTALL_DIR", t.TempDir())
	updater := selfUpdater{executable: binary, currentVersion: "0.8.1", apiBase: server.URL, downloadBase: server.URL, client: server.Client()}
	var out bytes.Buffer
	if err := updater.update(context.Background(), &out); err != nil {
		t.Fatal(err, out.String())
	}
	contents, _ := os.ReadFile(binary)
	if string(contents) != "updated findo binary\n" || !strings.Contains(out.String(), "0.8.2") {
		t.Fatalf("wrong result: %s %s", contents, out.String())
	}
}

func TestUpdateFailureKeepsExistingBinary(t *testing.T) {
	for _, failure := range []string{"http", "checksum", "missing checksum", "invalid version", "prerelease"} {
		t.Run(failure, func(t *testing.T) {
			binary := updateFixture(t, "bin/findo", true)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case failure == "http":
					http.Error(w, "unavailable", http.StatusServiceUnavailable)
				case strings.HasSuffix(r.URL.Path, "/latest"):
					switch failure {
					case "invalid version":
						fmt.Fprint(w, `{"tag_name":"../../bad"}`)
					case "prerelease":
						fmt.Fprint(w, `{"tag_name":"v0.8.2-rc.1","prerelease":true}`)
					default:
						fmt.Fprint(w, `{"tag_name":"v0.8.2"}`)
					}
				case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
					if failure == "checksum" {
						fmt.Fprintf(w, "%s  install.sh\n", strings.Repeat("0", 64))
					}
				default:
					fmt.Fprint(w, "invalid installer")
				}
			}))
			defer server.Close()
			updater := selfUpdater{executable: binary, currentVersion: "0.8.1", apiBase: server.URL, downloadBase: server.URL, client: server.Client()}
			if err := updater.update(context.Background(), io.Discard); err == nil {
				t.Fatal("invalid update succeeded")
			}
			contents, _ := os.ReadFile(binary)
			if string(contents) != "old findo binary\n" {
				t.Fatalf("existing installation was changed: %s", contents)
			}
		})
	}
}

func TestUpdateNoDowngradeOrRedownload(t *testing.T) {
	for _, current := range []string{"0.8.2", "0.9.0", "0.9.0-rc.1"} {
		var assets atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/latest") {
				fmt.Fprint(w, `{"tag_name":"v0.8.2"}`)
			} else {
				assets.Add(1)
			}
		}))
		updater := selfUpdater{executable: updateFixture(t, "bin/findo", true), currentVersion: current, apiBase: server.URL, downloadBase: server.URL, client: server.Client()}
		err := updater.update(context.Background(), io.Discard)
		server.Close()
		if err != nil || assets.Load() != 0 {
			t.Fatalf("%s: err=%v asset requests=%d", current, err, assets.Load())
		}
	}
	newer, err := newerStableVersion("0.8.2-rc.1", "v0.8.2")
	if err != nil || !newer {
		t.Fatal("stable release must supersede its own prerelease", err)
	}
	newer, err = newerStableVersion("0.9.0", "v0.10.0")
	if err != nil || !newer {
		t.Fatal("version comparison must be numeric", err)
	}
}

func TestInstallerChecksumRejectsAmbiguity(t *testing.T) {
	digest := sha256.Sum256([]byte("script"))
	valid := hex.EncodeToString(digest[:]) + "  install.sh\n"
	if checksum, err := installerChecksum([]byte(valid)); err != nil || checksum != hex.EncodeToString(digest[:]) {
		t.Fatal(checksum, err)
	}
	for _, value := range []string{"", valid + valid, "invalid  install.sh\n"} {
		if _, err := installerChecksum([]byte(value)); err == nil {
			t.Fatalf("invalid checksum accepted: %q", value)
		}
	}
}

func TestUpdateCommandHelpAndInvalidArguments(t *testing.T) {
	defer func() { _ = setLanguage("zh-CN") }()
	var out bytes.Buffer
	if err := Run([]string{"update", "--lang", "en", "--help"}, &out); err != nil || !strings.Contains(out.String(), "findo update") {
		t.Fatal(err, out.String())
	}
	if err := Run([]string{"update", "unexpected-directory"}, io.Discard); err == nil {
		t.Fatal("update accepted a directory argument")
	}
}
