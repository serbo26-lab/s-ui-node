package nodeagent

import (
	"net"
	"net/netip"
	"runtime"
	"sort"
	"sync"
	"time"
)

type InterfaceAddress struct {
	IP        string `json:"ip"`
	Interface string `json:"interface"`
	Up        bool   `json:"up"`
}

type AddressInventory struct {
	NodeID     uint64             `json:"node_id"`
	Epoch      string             `json:"epoch"`
	Version    uint32             `json:"version"`
	ObservedAt int64              `json:"observed_at"`
	Addresses  []InterfaceAddress `json:"addresses"`
}

func addressPoolVersion() uint32 {
	if runtime.GOOS == "linux" {
		return 1
	}
	return 0
}

type addressCache struct {
	mu      sync.Mutex
	updated time.Time
	value   []InterfaceAddress
	load    func() ([]InterfaceAddress, error)
}

func (c *addressCache) get(now time.Time, refresh bool) ([]InterfaceAddress, int64, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.updated.IsZero() || refresh || now.Sub(c.updated) >= time.Minute {
		load := c.load
		if load == nil {
			load = interfaceAddresses
		}
		value, err := load()
		if err != nil {
			return nil, 0, err
		}
		c.value, c.updated = value, now
	}
	return append([]InterfaceAddress{}, c.value...), c.updated.Unix(), nil
}

func interfaceAddresses() ([]InterfaceAddress, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	result := []InterfaceAddress{}
	for _, device := range interfaces {
		values, err := device.Addrs()
		if err != nil {
			return nil, err
		}
		for _, value := range values {
			prefix, err := netip.ParsePrefix(value.String())
			if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsGlobalUnicast() {
				continue
			}
			result = append(result, InterfaceAddress{prefix.Addr().String(), device.Name, device.Flags&net.FlagUp != 0})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].IP == result[j].IP {
			return result[i].Interface < result[j].Interface
		}
		return netip.MustParseAddr(result[i].IP).Less(netip.MustParseAddr(result[j].IP))
	})
	return result, nil
}

func (m *ManagerV2) Addresses(refresh bool) (AddressInventory, error) {
	m.mu.Lock()
	result := AddressInventory{NodeID: m.nodeID, Epoch: m.state.Epoch, Version: addressPoolVersion()}
	m.mu.Unlock()
	var err error
	result.Addresses, result.ObservedAt, err = m.addresses.get(time.Now(), refresh)
	return result, err
}
