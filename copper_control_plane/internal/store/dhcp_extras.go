package store

import (
	"encoding/json"
	"fmt"

	"copper_dhcp"
)

const (
	settingAgentDHCPExtras = "agent_dhcp_form_extras"
	settingLocalDHCPExtras = "local_dhcp_form_extras"
)

// DHCPFormExtras tracks the exact entries the admin explicitly typed into the
// "Additional allow MACs" and "Additional reservations" textareas so they never
// vanish from those boxes when a MAC later appears in inventory, OOB sync, or
// active DHCP leases.
type DHCPFormExtras struct {
	AllowMACs    []string                  `json:"allow_macs,omitempty"`
	Reservations []copper_dhcp.Reservation `json:"reservations,omitempty"`
}

func (s *Store) GetAgentDHCPExtras() (DHCPFormExtras, error) {
	return s.getDHCPExtras(settingAgentDHCPExtras)
}

func (s *Store) SaveAgentDHCPExtras(ex DHCPFormExtras) error {
	return s.saveDHCPExtras(settingAgentDHCPExtras, ex)
}

func (s *Store) GetLocalDHCPExtras() (DHCPFormExtras, error) {
	return s.getDHCPExtras(settingLocalDHCPExtras)
}

func (s *Store) SaveLocalDHCPExtras(ex DHCPFormExtras) error {
	return s.saveDHCPExtras(settingLocalDHCPExtras, ex)
}

func (s *Store) getDHCPExtras(key string) (DHCPFormExtras, error) {
	raw, err := s.GetSetting(key)
	if err != nil || raw == "" {
		return DHCPFormExtras{}, err
	}
	var ex DHCPFormExtras
	if err := json.Unmarshal([]byte(raw), &ex); err != nil {
		return DHCPFormExtras{}, fmt.Errorf("parse %s: %w", key, err)
	}
	return ex, nil
}

func (s *Store) saveDHCPExtras(key string, ex DHCPFormExtras) error {
	b, err := json.Marshal(ex)
	if err != nil {
		return err
	}
	return s.SetSetting(key, string(b))
}
