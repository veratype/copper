package provision

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCidataUserDataDHCP(t *testing.T) {
	c := Cidata{
		Hostname:    "node1",
		Username:    "ubuntu",
		Password:    "secret",
		NetworkMode: NetDHCP,
		Interface:   "ens3",
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	ud := c.UserData()
	for _, want := range []string{"#cloud-config", "hostname: node1", "name: ubuntu"} {
		if !strings.Contains(ud, want) {
			t.Fatalf("user-data missing %q\n%s", want, ud)
		}
	}
	// Network belongs in network-config, not user-data.
	if strings.Contains(ud, "network:") || strings.Contains(ud, "dhcp4:") {
		t.Fatalf("user-data must not embed network config:\n%s", ud)
	}
	nc := c.NetworkConfig()
	for _, want := range []string{"version: 2", "ens3:", "dhcp4: true"} {
		if !strings.Contains(nc, want) {
			t.Fatalf("network-config missing %q\n%s", want, nc)
		}
	}
}

func TestCidataNetworkConfigStaticWithMAC(t *testing.T) {
	c := Cidata{
		Username:    "admin",
		Password:    "x",
		NetworkMode: NetStatic,
		Interface:   "eth0",
		MAC:         "aa:bb:cc:dd:ee:ff",
		AddressCIDR: "10.0.0.5/24",
		Gateway:     "10.0.0.1",
		DNS:         []string{"1.1.1.1"},
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	nc := c.NetworkConfig()
	for _, want := range []string{
		"dhcp4: false", "10.0.0.5/24", "macaddress:", "aa:bb:cc:dd:ee:ff",
		"set-name: eth0", "via: 10.0.0.1",
	} {
		if !strings.Contains(nc, want) {
			t.Fatalf("network-config missing %q\n%s", want, nc)
		}
	}
	// NoCloud seed is unwrapped; netplan drop-in must wrap under network:.
	if strings.HasPrefix(strings.TrimSpace(nc), "network:") {
		t.Fatalf("NoCloud network-config must not wrap under network:\n%s", nc)
	}
	np := c.NetplanConfig()
	for _, want := range []string{"network:", "  version: 2", "  ethernets:", "aa:bb:cc:dd:ee:ff"} {
		if !strings.Contains(np, want) {
			t.Fatalf("netplan missing %q\n%s", want, np)
		}
	}
}

func TestLooksLikePartition(t *testing.T) {
	cases := map[string]bool{
		"sda":       false,
		"sda1":      true,
		"nvme0n1":   false,
		"nvme0n1p1": true,
		"vda":       false,
		"vda2":      true,
		"md0":       false,
		"md127":     false,
		"md0p1":     true,
	}
	for name, want := range cases {
		if got := looksLikePartition(name); got != want {
			t.Errorf("%s: got %v want %v", name, got, want)
		}
	}
}

func TestCidataRejectsBadHostname(t *testing.T) {
	c := Cidata{
		Hostname:    "{myhost}-1",
		Username:    "ubuntu",
		Password:    "x",
		NetworkMode: NetDHCP,
		Interface:   "ens3",
	}
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid hostname error")
	}
}

func TestGrubCmdlineExtraNormalizeAndValidate(t *testing.T) {
	c := Cidata{
		Username:         "ubuntu",
		Password:         "x",
		NetworkMode:      NetDHCP,
		Interface:        "ens3",
		GrubCmdlineExtra: "  console=ttyS0,115200n8   intel_iommu=on  ",
	}
	c = c.Normalize()
	if c.GrubCmdlineExtra != "console=ttyS0,115200n8 intel_iommu=on" {
		t.Fatalf("normalize: got %q", c.GrubCmdlineExtra)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := c
	bad.GrubCmdlineExtra = `console=ttyS0; rm -rf /`
	if err := bad.Validate(); err == nil {
		t.Fatal("expected reject for shell metacharacters")
	}
}

func TestGrubDropInAndFinal(t *testing.T) {
	got := GrubDropInContent("console=ttyS0,115200n8")
	for _, want := range []string{
		"GRUB_CMDLINE_LINUX_DEFAULT=",
		"$GRUB_CMDLINE_LINUX_DEFAULT console=ttyS0,115200n8",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("drop-in missing %q\n%s", want, got)
		}
	}
	if GrubDropInContent("  ") != "" {
		t.Fatal("empty extras should yield empty drop-in")
	}
	final := FormatGrubCmdlineFinal("quiet splash", "console=ttyS0")
	if final != "quiet splash console=ttyS0" {
		t.Fatalf("final: got %q", final)
	}
	if FormatGrubCmdlineFinal("", "a=b") != "a=b" {
		t.Fatal("final with empty existing")
	}
}

func TestCidataNTPOptionalAndMultiline(t *testing.T) {
	// Optional: empty NTP leaves user-data without an ntp: block.
	plain := Cidata{
		Hostname:    "node1",
		Username:    "ubuntu",
		Password:    "secret",
		NetworkMode: NetDHCP,
		Interface:   "ens3",
	}
	if err := plain.Validate(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(plain.UserData(), "ntp:") {
		t.Fatalf("empty NTP must not emit ntp: block:\n%s", plain.UserData())
	}

	// Multiline + comma + comments + duplicates + IPv4 + IPv6 + FQDN.
	c := Cidata{
		Hostname:    "node1",
		Username:    "ubuntu",
		Password:    "secret",
		NetworkMode: NetDHCP,
		Interface:   "ens3",
		NTPServers: []string{
			"# internal ntp\n10.0.0.10\n10.0.0.11, ntp1.corp.local # primary",
			"NTP1.CORP.LOCAL",
			"2001:db8::123",
		},
	}
	c = c.Normalize()
	want := []string{"10.0.0.10", "10.0.0.11", "ntp1.corp.local", "2001:db8::123"}
	if len(c.NTPServers) != len(want) {
		t.Fatalf("got %v want %v", c.NTPServers, want)
	}
	for i := range want {
		if c.NTPServers[i] != want[i] {
			t.Fatalf("ntp[%d]=%q want %q", i, c.NTPServers[i], want[i])
		}
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	ud := c.UserData()
	for _, needle := range []string{
		"ntp:\n",
		"  enabled: true\n",
		"  ntp_client: auto\n",
		"  pools: []\n",
		"  servers:\n",
		"    - 10.0.0.10\n",
		"    - 10.0.0.11\n",
		"    - ntp1.corp.local\n",
		"    - \"2001:db8::123\"\n",
	} {
		if !strings.Contains(ud, needle) {
			t.Fatalf("user-data missing %q:\n%s", needle, ud)
		}
	}
}

func TestCidataNTPRejectsInvalid(t *testing.T) {
	for _, bad := range []string{
		"not a host!",
		"10.0.0.1;rm -rf /",
		"http://10.0.0.1",
		"{ntp-1}",
	} {
		c := Cidata{
			Username:    "ubuntu",
			Password:    "x",
			NetworkMode: NetDHCP,
			Interface:   "ens3",
			NTPServers:  []string{bad},
		}
		if err := c.Validate(); err == nil {
			t.Fatalf("expected error for invalid NTP server %q", bad)
		}
		if _, err := ParseNTPList(bad); err == nil {
			t.Fatalf("ParseNTPList expected error for %q", bad)
		}
	}
}

func TestBuildInjectScript_NTPDetection(t *testing.T) {
	c := Cidata{
		Hostname:    "node1",
		Username:    "ubuntu",
		Password:    "secret",
		NetworkMode: NetDHCP,
		Interface:   "ens3",
		NTPServers:  []string{"10.0.0.10", "10.0.0.11"},
	}
	script := buildInjectScript("/dev/sda", c.UserData(), c.MetaData(), c.NetworkConfig(), c.NetplanConfig(), "", 0)
	if strings.Contains(script, "%!") {
		t.Fatalf("fmt.Sprintf formatting artifact in inject script:\n%s", script)
	}
	for _, needle := range []string{
		"chronyd",
		"systemd-timesyncd",
		"NTP_CLIENT_DETECTED=",
		"NTP_CLIENT_APPLIED=",
		"NTP_OK client=",
		"chrony.service",
		"chronyd.service",
		"systemd-timesyncd.service",
	} {
		if !strings.Contains(script, needle) {
			t.Fatalf("inject script missing %q", needle)
		}
	}
}

func TestNTPDetectShellSnippet_RealBash(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux bash test")
	}
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash not found")
	}

	c := Cidata{
		Hostname:    "node1",
		Username:    "ubuntu",
		Password:    "super-secret-pw",
		NetworkMode: NetDHCP,
		Interface:   "ens3",
		NTPServers:  []string{"10.0.0.10", "10.0.0.11"},
	}

	mkExec := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mkFile := func(p, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	cases := []struct {
		name       string
		setup      func(mnt string)
		wantClient string
		wantWarn   bool
	}{
		{
			name: "ubuntu_timesyncd",
			setup: func(mnt string) {
				mkFile(filepath.Join(mnt, "etc/os-release"), "ID=ubuntu\nVERSION_ID=\"24.04\"\n")
				mkExec(filepath.Join(mnt, "usr/lib/systemd/systemd-timesyncd"))
			},
			wantClient: "systemd-timesyncd",
		},
		{
			name: "rocky_chrony",
			setup: func(mnt string) {
				mkFile(filepath.Join(mnt, "etc/os-release"), "ID=\"rocky\"\nVERSION_ID=\"9.4\"\n")
				mkExec(filepath.Join(mnt, "usr/sbin/chronyd"))
				mkFile(filepath.Join(mnt, "etc/systemd/system/multi-user.target.wants/chronyd.service"), "")
			},
			wantClient: "chrony",
		},
		{
			name: "both_bins_timesyncd_enabled",
			setup: func(mnt string) {
				mkExec(filepath.Join(mnt, "usr/sbin/chronyd"))
				mkExec(filepath.Join(mnt, "lib/systemd/systemd-timesyncd"))
				mkFile(filepath.Join(mnt, "etc/systemd/system/sysinit.target.wants/systemd-timesyncd.service"), "")
			},
			wantClient: "systemd-timesyncd",
		},
		{
			name: "both_bins_chrony_enabled",
			setup: func(mnt string) {
				mkExec(filepath.Join(mnt, "usr/sbin/chronyd"))
				mkExec(filepath.Join(mnt, "lib/systemd/systemd-timesyncd"))
				mkFile(filepath.Join(mnt, "etc/systemd/system/multi-user.target.wants/chrony.service"), "")
			},
			wantClient: "chrony",
		},
		{
			name: "ntpd_only",
			setup: func(mnt string) {
				mkExec(filepath.Join(mnt, "usr/sbin/ntpd"))
			},
			wantClient: "auto",
		},
		{
			name:       "none_installed",
			setup:      func(mnt string) {},
			wantClient: "auto",
			wantWarn:   true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			mnt := filepath.Join(tmp, "mnt")
			seed := filepath.Join(tmp, "seed")
			if err := os.MkdirAll(mnt, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(seed, 0o755); err != nil {
				t.Fatal(err)
			}
			tc.setup(mnt)
			udPath := filepath.Join(seed, "user-data")
			if err := os.WriteFile(udPath, []byte(c.UserData()), 0o644); err != nil {
				t.Fatal(err)
			}

			script := "set -euo pipefail\nTMP=" + tmp + "\n" + ntpDetectShellSnippet() + `
awk '/^ntp:/{p=1; print; next} p && /^[^[:space:]]/{p=0} p{print}' "$TMP/seed/user-data"
`
			cmd := exec.Command("bash", "-c", script)
			outBytes, err := cmd.CombinedOutput()
			out := string(outBytes)
			if err != nil {
				t.Fatalf("bash failed: %v\n%s", err, out)
			}
			if strings.Contains(out, "super-secret-pw") {
				t.Fatalf("output leaked chpasswd password!\n%s", out)
			}
			if tc.wantWarn && !strings.Contains(out, "WARN:") {
				t.Fatalf("expected WARN in output:\n%s", out)
			}
			if !tc.wantWarn && strings.Contains(out, "WARN:") {
				t.Fatalf("unexpected WARN in output:\n%s", out)
			}
			gotBytes, err := os.ReadFile(udPath)
			if err != nil {
				t.Fatal(err)
			}
			gotUD := string(gotBytes)
			wantLine := "  ntp_client: " + tc.wantClient + "\n"
			if !strings.Contains(gotUD, wantLine) {
				t.Fatalf("user-data missing %q:\n%s\n--- output ---\n%s", wantLine, gotUD, out)
			}
		})
	}
}
