package copper_dhcp

import (
	"fmt"
	"net"
	"strings"
)

// MACPattern represents a validated wildcard MAC rule (e.g. "fa:fb:fc:*",
// "fa:fb:*:01", "fa:fb:fc:1*", "fa:fb:fc:??:??:01").
type MACPattern struct {
	Raw    string   // canonical lowercase colon-separated rule
	octets []string // 1..6 validated octet patterns
}

// Match reports whether a canonical 6-octet lowercase MAC (e.g. "fa:fb:fc:12:34:56")
// matches this pattern.
func (p MACPattern) Match(mac string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(mac)), ":")
	if len(parts) != 6 {
		return false
	}
	return matchMACOctets(p.octets, parts)
}

func matchMACOctets(pat, mac []string) bool {
	if len(pat) == 0 {
		return len(mac) == 0
	}
	cur := pat[0]
	// Trailing prefix-wildcard octet like "1*" matches 1 octet starting with '1' plus all remaining octets.
	if len(cur) == 2 && cur[1] == '*' {
		if len(mac) == 0 || len(pat) != 1 {
			return false
		}
		return len(mac[0]) == 2 && mac[0][0] == cur[0]
	}
	if cur == "*" {
		// Standalone "*" matches 1 or more octets.
		if len(pat) == 1 {
			return len(mac) >= 1
		}
		for take := 1; take <= len(mac); take++ {
			if matchMACOctets(pat[1:], mac[take:]) {
				return true
			}
		}
		return false
	}
	// Concrete 2-char octet (hex digits and/or '?').
	if len(mac) == 0 || !matchSingleOctet(cur, mac[0]) {
		return false
	}
	return matchMACOctets(pat[1:], mac[1:])
}

func matchSingleOctet(pat, oct string) bool {
	if len(pat) != 2 || len(oct) != 2 {
		return false
	}
	for i := 0; i < 2; i++ {
		if pat[i] != '?' && pat[i] != oct[i] {
			return false
		}
	}
	return true
}

// NormalizeMACRule validates and canonicalizes an AllowMACs / DenyMACs entry.
// It accepts either an exact MAC (e.g. "AA:BB:CC:DD:EE:01") or a wildcard
// pattern (e.g. "FA:FB:FC:*", "FA-FB-FC-*", "fa:fb:*:01", "fa:fb:fc:1*",
// "fa:fb:fc:??:??:01").
// Returns canonical string, whether it is a wildcard pattern, and any error.
func NormalizeMACRule(raw string) (canonical string, isWildcard bool, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false, fmt.Errorf("empty mac")
	}
	if !strings.ContainsAny(s, "*?") {
		exact, err := normalizeMAC(s)
		if err != nil {
			return "", false, err
		}
		return exact, false, nil
	}
	p, err := ParseMACPattern(s)
	if err != nil {
		return "", false, err
	}
	return p.Raw, true, nil
}

// ParseMACPattern validates and parses a wildcard MAC pattern.
// Accepted examples:
//   - "FA:FB:FC:*" or "FA-FB-FC-*" (prefix match)
//   - "FA:FB:FC:*:*:*"
//   - "FA:FB:*:01" or "*:dd:ee:01"
//   - "FA:FB:FC:1*" (nibble prefix on final octet)
//   - "FA:FB:FC:??:??:01"
func ParseMACPattern(raw string) (MACPattern, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return MACPattern{}, fmt.Errorf("empty mac pattern")
	}
	// Normalize hyphen separators to colons.
	s = strings.ReplaceAll(s, "-", ":")

	parts := strings.Split(s, ":")
	if len(parts) < 1 || len(parts) > 6 {
		return MACPattern{}, fmt.Errorf("invalid mac pattern %q: must have 1 to 6 octets", raw)
	}

	hexCount := 0
	hasMultiWildcard := false
	for i, part := range parts {
		if part == "" {
			return MACPattern{}, fmt.Errorf("invalid mac pattern %q: empty octet", raw)
		}
		if part == "*" {
			hasMultiWildcard = true
			continue
		}
		if len(part) != 2 {
			return MACPattern{}, fmt.Errorf("invalid mac pattern %q: octet %q must be 2 hex/wildcard chars or '*'", raw, part)
		}
		// Partial nibble prefix like "1*" is allowed only as the final octet.
		if part[1] == '*' {
			if i != len(parts)-1 || !isHexChar(part[0]) {
				return MACPattern{}, fmt.Errorf("invalid mac pattern %q: partial wildcard %q only valid as final octet", raw, part)
			}
			hexCount++
			hasMultiWildcard = true
			continue
		}
		for j := 0; j < 2; j++ {
			c := part[j]
			if isHexChar(c) {
				hexCount++
			} else if c == '?' {
				// single hex wildcard
			} else {
				return MACPattern{}, fmt.Errorf("invalid mac pattern %q: invalid character %q", raw, c)
			}
		}
	}

	if hexCount == 0 {
		return MACPattern{}, fmt.Errorf("invalid mac pattern %q: must include at least one hex digit (use allow_all instead of matching everything)", raw)
	}
	// Without a '*' wildcard, '?' patterns must specify all 6 octets.
	if !hasMultiWildcard && len(parts) != 6 {
		return MACPattern{}, fmt.Errorf("invalid mac pattern %q: without '*', pattern must specify 6 octets", raw)
	}
	// Verify it could actually match a valid 6-octet MAC (e.g. reject >6 concrete octets already handled above).
	return MACPattern{
		Raw:    strings.Join(parts, ":"),
		octets: parts,
	}, nil
}

func isHexChar(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')
}

// MatchMACPattern reports whether hw matches a wildcard or exact MAC rule.
func MatchMACPattern(rule string, hw net.HardwareAddr) bool {
	key := macKey(hw)
	if key == "" {
		return false
	}
	canon, isWild, err := NormalizeMACRule(rule)
	if err != nil {
		return false
	}
	if !isWild {
		return canon == key
	}
	p, err := ParseMACPattern(canon)
	if err != nil {
		return false
	}
	return p.Match(key)
}
