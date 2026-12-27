package web

import (
	"net/url"
	"testing"

	"copper_control_plane/internal/store"
)

func TestHardwareListFilterMatch(t *testing.T) {
	hw := &store.HardwareFacts{
		CPUCount:  2,
		CPUModels: []string{"Xeon Gold 6330"},
		CPUSummary: "2× Xeon Gold 6330",
		RAMGiB:    256,
		HasGPU:    true,
		GPUCount:  2,
		GPUModels: []string{"NVIDIA A100"},
		NICCount:  8,
		PSUCount:  2,
		Storage: []store.StorageFact{
			{Key: "HDD", Count: 20},
			{Key: "NVMe", Count: 2},
			{Key: "SATA-SSD", Count: 1},
		},
	}
	cases := []struct {
		q    string
		want bool
	}{
		{"", true},
		{"cpu=Xeon&ram_min=128", true},
		{"cpu=EPYC", false},
		{"ram_min=512", false},
		{"gpu=any&cpu=6330&ram_min=128", true},
		{"gpu=A100&hdd_min=20&nvme_min=2", true},
		{"gpu=none", false},
		{"nic_min=8&psu_min=2&ssd_min=3", true},
		{"ssd_min=4", false},
		{"hdd_min=24", false},
	}
	for _, tc := range cases {
		f := parseHardwareListFilter(mustQuery(t, tc.q))
		if got := f.Match(hw); got != tc.want {
			t.Fatalf("%q: got %v want %v (filter=%+v)", tc.q, got, tc.want, f)
		}
	}
	if parseHardwareListFilter(mustQuery(t, "gpu=any")).Match(nil) {
		t.Fatal("nil hardware should fail closed")
	}
}

func TestHardwareListFilterNotOperators(t *testing.T) {
	xeonA100 := &store.HardwareFacts{
		CPUCount: 2, CPUModels: []string{"Xeon Gold 6330"}, CPUSummary: "2× Xeon Gold 6330",
		RAMGiB: 256, HasGPU: true, GPUCount: 2, GPUModels: []string{"NVIDIA A100"},
	}
	epycNoGPU := &store.HardwareFacts{
		CPUCount: 2, CPUModels: []string{"AMD EPYC 9654"}, CPUSummary: "2× AMD EPYC 9654",
		RAMGiB: 512, HasGPU: false,
	}

	cases := []struct {
		q      string
		hw     *store.HardwareFacts
		want   bool
		reason string
	}{
		{"cpu_not=EPYC", xeonA100, true, "Xeon should pass NOT EPYC"},
		{"cpu_not=EPYC", epycNoGPU, false, "EPYC should fail NOT EPYC"},
		{"cpu=!EPYC", xeonA100, true, "!EPYC shorthand should pass Xeon"},
		{"cpu=!EPYC", epycNoGPU, false, "!EPYC shorthand should exclude EPYC"},
		{"gpu_type_not=A100", xeonA100, false, "A100 should fail NOT A100"},
		{"gpu_type_not=A100", epycNoGPU, true, "no-GPU box should pass NOT A100"},
		{"gpu_type=!A100", xeonA100, false, "!A100 shorthand should exclude A100"},
		{"ram_min=256&cpu_not=EPYC&gpu_type_not=H100", xeonA100, true, "combined AND + NOT should match Xeon A100"},
		{"gpu=any&hw_not=1", xeonA100, false, "invert(gpu=any) should exclude GPU box"},
		{"gpu=any&hw_not=1", epycNoGPU, true, "invert(gpu=any) should match no-GPU box"},
		{"cpu=Xeon&ram_min=256&hw_not=1", xeonA100, false, "invert(Xeon & 256G) excludes Xeon 256G"},
		{"cpu=Xeon&ram_min=256&hw_not=1", epycNoGPU, true, "invert(Xeon & 256G) matches EPYC 512G"},
		{"hw_not=1", nil, true, "hw_not alone without criteria is inactive"},
		{"cpu_not=EPYC", nil, false, "nil hardware fails closed on active hardware filter"},
	}
	for _, tc := range cases {
		f := parseHardwareListFilter(mustQuery(t, tc.q))
		if got := f.Match(tc.hw); got != tc.want {
			t.Fatalf("%s (%q): got %v want %v (filter=%+v)", tc.reason, tc.q, got, tc.want, f)
		}
	}
}

// Reproduces the exact user scenario:
//   - 1 server labeled: svc4, lenovo, installed, gpu (with NVIDIA A100)
//   - 2 servers labeled: svc4, lenovo, installed (no GPU)
// Tests:
//   1. installed AND gpu -> 1 server
//   2. installed AND NOT gpu -> 2 servers (via not_label=gpu and shorthand label=!gpu)
//   3. svc4 AND NOT gpu AND hardware filter (RAM/CPU/NOT)
func TestServerListFilter_LabelsAndHardware_AND_and_NOT(t *testing.T) {
	servers := []store.Server{
		{
			ID: 1, Name: "lenovo-gpu-01", Status: store.StatusBound,
			Labels: []string{"svc4", "lenovo", "installed", "gpu"},
			Hardware: &store.HardwareFacts{
				CPUCount: 2, CPUModels: []string{"Xeon Platinum 8468"}, RAMGiB: 512,
				HasGPU: true, GPUCount: 4, GPUModels: []string{"NVIDIA A100"},
			},
		},
		{
			ID: 2, Name: "lenovo-cpu-01", Status: store.StatusBound,
			Labels: []string{"svc4", "lenovo", "installed"},
			Hardware: &store.HardwareFacts{
				CPUCount: 2, CPUModels: []string{"Xeon Gold 6430"}, RAMGiB: 256,
				HasGPU: false,
			},
		},
		{
			ID: 3, Name: "lenovo-cpu-02", Status: store.StatusBound,
			Labels: []string{"svc4", "lenovo", "installed"},
			Hardware: &store.HardwareFacts{
				CPUCount: 2, CPUModels: []string{"AMD EPYC 9654"}, RAMGiB: 256,
				HasGPU: false,
			},
		},
	}

	names := func(rawQuery string) []string {
		f := parseServerListFilter(mustQuery(t, rawQuery))
		got := applyServerListFilter(servers, f)
		out := make([]string, 0, len(got))
		for _, s := range got {
			out = append(out, s.Name)
		}
		return out
	}

	// 1) installed AND gpu -> only lenovo-gpu-01
	if got := names("label=installed&label=gpu"); len(got) != 1 || got[0] != "lenovo-gpu-01" {
		t.Fatalf("installed AND gpu = %v, want [lenovo-gpu-01]", got)
	}

	// 2) installed AND NOT gpu -> lenovo-cpu-01, lenovo-cpu-02
	if got := names("label=installed&not_label=gpu"); len(got) != 2 || got[0] != "lenovo-cpu-01" || got[1] != "lenovo-cpu-02" {
		t.Fatalf("installed AND NOT gpu = %v, want [lenovo-cpu-01 lenovo-cpu-02]", got)
	}

	// 2b) shorthand label=installed&label=!gpu
	if got := names("label=installed&label=!gpu"); len(got) != 2 || got[0] != "lenovo-cpu-01" || got[1] != "lenovo-cpu-02" {
		t.Fatalf("installed AND !gpu = %v, want [lenovo-cpu-01 lenovo-cpu-02]", got)
	}

	// 3) installed AND NOT gpu AND NOT EPYC -> only lenovo-cpu-01
	if got := names("label=installed&not_label=gpu&cpu_not=EPYC"); len(got) != 1 || got[0] != "lenovo-cpu-01" {
		t.Fatalf("installed AND NOT gpu AND cpu_not=EPYC = %v, want [lenovo-cpu-01]", got)
	}

	// 4) installed AND hardware NOT (gpu=any + hw_not=1) -> lenovo-cpu-01, lenovo-cpu-02
	if got := names("label=installed&gpu=any&hw_not=1"); len(got) != 2 || got[0] != "lenovo-cpu-01" || got[1] != "lenovo-cpu-02" {
		t.Fatalf("installed AND NOT(gpu=any) = %v, want [lenovo-cpu-01 lenovo-cpu-02]", got)
	}

	// 5) contradictory label=gpu&not_label=gpu -> empty
	if got := names("label=gpu&not_label=gpu"); len(got) != 0 {
		t.Fatalf("gpu AND NOT gpu = %v, want empty", got)
	}
}

func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	v, err := url.ParseQuery(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}
