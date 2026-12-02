package nodes

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodeagent"
	"github.com/alireza0/s-ui/nodes/addresses"
	"gorm.io/gorm"
)

func addressCertificateRequest(node model.Node, domain model.NodeDomainBinding, request *nodeagent.CertificateRequest) error {
	db := database.GetDB()
	var pool model.NodeAddressPool
	found := db.Where(whereNodeID, node.Id).Find(&pool)
	if found.Error != nil || found.RowsAffected == 0 {
		return found.Error
	}
	if !addressPoolMatches(pool, node, domain) {
		return nil
	}
	request.ExpectedIP = pool.CertificateIP
	if request.ExpectedIP == "" {
		return errors.New("node_address_pool_invalid")
	}
	if node.AgentAddressPoolVersion < 1 {
		return errors.New("node_address_agent_update_required")
	}
	if request.Method != "http01" {
		return nil
	}
	members, err := loadAddressMembers(db, node.Id)
	if err != nil {
		return err
	}
	for _, member := range members {
		request.ExpectedIPs = append(request.ExpectedIPs, member.IP)
	}
	sort.Strings(request.ExpectedIPs)
	return nil
}

func verifyNodeDomainAddress(ctx context.Context, node model.Node, domain model.NodeDomainBinding) error {
	db := database.GetDB()
	var pool model.NodeAddressPool
	found := db.Where(whereNodeID, node.Id).Find(&pool)
	if found.Error != nil {
		return found.Error
	}
	if found.RowsAffected == 0 || !addressPoolMatches(pool, node, domain) {
		return verifyDomainAddress(ctx, domain.FQDN, domain.ExpectedIP)
	}
	members, err := loadAddressMembers(db, node.Id)
	if err != nil {
		return err
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	answers, err := resourceLookupIP(lookupCtx, strings.TrimSuffix(domain.FQDN, ".")+".")
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return errDNSAddressNotResolved
		}
		return errDNSLookupFailed
	}
	if len(answers) == 0 {
		return errDNSAddressNotResolved
	}
	for _, answer := range answers {
		if !addressMemberExists(members, answer.IP.String()) {
			return errors.New("dns_address_mismatch")
		}
	}
	return nil
}

func validateAddressListeners(tx *gorm.DB, id uint, members []addresses.Member) error {
	var inbounds []model.NodeInbound
	if err := tx.Where("node_id = ? AND enable = ? AND retired = ?", id, true, false).Find(&inbounds).Error; err != nil {
		return err
	}
	for _, inbound := range inbounds {
		if err := validateAddressListener(inbound.Options, members); err != nil {
			return err
		}
	}
	entries := make([]SpecEntry, 0, len(inbounds))
	for _, inbound := range inbounds {
		entries = append(entries, SpecEntry{Protocol: inbound.Type, Enable: true, Options: inbound.Options})
	}
	return validateRealityTargets(entries, addressAliases(members))
}

func addressAliases(members []addresses.Member) []string {
	result := make([]string, 0, len(members))
	for _, member := range members {
		result = append(result, member.IP)
	}
	return result
}

func materializedResourceContext(tx *gorm.DB, node model.Node, ctx *ResolveContext) ([]addresses.Member, error) {
	if err := resourceTLSContext(tx, node, ctx); err != nil {
		return nil, err
	}
	return loadAddressMembers(tx, node.Id)
}

func validatePoolEntries(entries []SpecEntry, members []addresses.Member) error {
	for _, entry := range entries {
		if entry.Enable {
			if err := validateAddressListener(entry.Options, members); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateAddressListener(options json.RawMessage, members []addresses.Member) error {
	var value struct {
		Listen string `json:"listen"`
	}
	if err := json.Unmarshal(options, &value); err != nil {
		return err
	}
	// An explicitly bound pool member cannot accept another member's packets.
	// Other addresses may be internal NAT targets and are not rewritten here.
	if len(members) > 1 && addressMemberExists(members, value.Listen) {
		return errors.New("node_address_listener_conflict")
	}
	return nil
}
