package web

import (
	"fmt"

	"copper_dhcp"
)

const purgeConfirmPhrase = "PURGE"

func (s *Server) purgeAgentOOBDHCP() []string {
	var notes []string
	if s.agent == nil {
		return []string{"copper_bmc: no agent client configured"}
	}

	role, err := s.agent.DHCPRoleEnabled()
	if err != nil {
		mode := "listen"
		if s.agent.IsPollMode() {
			mode = "poll"
		}
		notes = append(notes, fmt.Sprintf("copper_bmc (%s): unreachable — %v (OOB DHCP on agent not cleared)", mode, err))
		return notes
	}
	if !role {
		notes = append(notes, "copper_bmc: DHCP role disabled — skipped OOB config/leases clear")
		return notes
	}

	disabled := copper_dhcp.Config{Enabled: false}
	if err := s.pushDHCP(disabled); err != nil {
		notes = append(notes, "OOB DHCP disable push: "+err.Error())
	} else if s.agent.IsPollMode() {
		notes = append(notes, "OOB DHCP disabled on agent (poll)")
	} else {
		notes = append(notes, "OOB DHCP disabled on agent (listen)")
	}

	if _, err := s.agent.ClearDHCPLeases(); err != nil {
		notes = append(notes, "OOB DHCP leases clear: "+err.Error())
	} else {
		notes = append(notes, "OOB DHCP leases cleared on agent")
	}
	return notes
}
