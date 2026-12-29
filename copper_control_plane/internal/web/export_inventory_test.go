package web

import (
	"encoding/json"
	"strings"
	"testing"

	"copper_control_plane/internal/store"
)

func TestEnrichInventoryExportPayload(t *testing.T) {
	srv := &store.Server{
		ProvisionedHostname: "node-01",
		ProvisionedIPCIDR:   "10.0.0.20/24",
		ProvisionedGW:       "10.0.0.1",
		ProvisionedDNS:      "1.1.1.1, 8.8.8.8",
		ProvisionedNTP:      "10.0.0.10, 10.0.0.11",
		Labels:              []string{"prod", "gpu", "rack-1"},
	}
	raw := `{
  "system": {"name": "host"},
  "counts": {"cpu": 2}
}`
	out, err := enrichInventoryExportPayload(raw, srv)
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	if root["provisioned_hostname"] != "node-01" {
		t.Fatalf("hostname %v", root["provisioned_hostname"])
	}
	if root["provisioned_ip_cidr"] != "10.0.0.20/24" {
		t.Fatalf("cidr %v", root["provisioned_ip_cidr"])
	}
	if root["provisioned_gw"] != "10.0.0.1" {
		t.Fatalf("gw %v", root["provisioned_gw"])
	}
	if root["provisioned_dns"] != "1.1.1.1, 8.8.8.8" {
		t.Fatalf("dns %v", root["provisioned_dns"])
	}
	if root["provisioned_ntp"] != "10.0.0.10, 10.0.0.11" {
		t.Fatalf("ntp %v", root["provisioned_ntp"])
	}
	labels, ok := root["labels"].([]any)
	if !ok || len(labels) != 3 {
		t.Fatalf("labels %v", root["labels"])
	}
	if labels[0] != "prod" || labels[1] != "gpu" || labels[2] != "rack-1" {
		t.Fatalf("labels order/content %v", labels)
	}
	sys, _ := root["system"].(map[string]any)
	if sys["name"] != "host" {
		t.Fatalf("inventory system lost: %v", root["system"])
	}
	if !strings.HasSuffix(string(out), "\n") {
		t.Fatal("expected trailing newline")
	}
}

func TestEnrichInventoryExportPayloadEmptyFields(t *testing.T) {
	out, err := enrichInventoryExportPayload(`{"network":[]}`, &store.Server{})
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(out, &root); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"provisioned_hostname", "provisioned_ip_cidr", "provisioned_gw", "provisioned_dns", "provisioned_ntp"} {
		if _, ok := root[k]; !ok {
			t.Fatalf("missing key %s", k)
		}
		if root[k] != "" {
			t.Fatalf("%s want empty, got %v", k, root[k])
		}
	}
	labels, ok := root["labels"].([]any)
	if !ok {
		t.Fatalf("labels type %T", root["labels"])
	}
	if len(labels) != 0 {
		t.Fatalf("want empty labels array, got %v", labels)
	}
}

func TestEnrichInventoryExportPayloadInvalidJSON(t *testing.T) {
	if _, err := enrichInventoryExportPayload("{not-json", &store.Server{}); err == nil {
		t.Fatal("expected error")
	}
}
