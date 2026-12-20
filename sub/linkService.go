package sub

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/util"
)

type Link struct {
	Type   string `json:"type"`
	Remark string `json:"remark"`
	Uri    string `json:"uri"`
}

type LinkService struct {
}

func (s *LinkService) GetLinks(linkJson *json.RawMessage, types string, clientInfo string) []string {
	links := []Link{}
	var result []string
	err := json.Unmarshal(*linkJson, &links)
	if err != nil {
		return nil
	}
	for _, link := range links {
		switch link.Type {
		case "external":
			result = append(result, link.Uri)
		case "sub":
			subLinks := util.GetExternalLink(link.Uri)
			result = append(result, strings.Split(subLinks, "\n")...)
		case "local":
			if types == "all" {
				result = append(result, s.addClientInfo(link.Uri, clientInfo))
			}
		}
	}
	return result
}

func (s *LinkService) GetExternalOutbounds(linkJson *json.RawMessage) ([]map[string]interface{}, []string) {
	return s.getExternalOutbounds(linkJson, false)
}

func (s *LinkService) GetExternalOutboundsForClash(linkJson *json.RawMessage) ([]map[string]interface{}, []string) {
	return s.getExternalOutbounds(linkJson, true)
}

func (s *LinkService) getExternalOutbounds(linkJson *json.RawMessage, forClash bool, reserved ...string) ([]map[string]interface{}, []string) {
	links := []Link{}
	err := json.Unmarshal(*linkJson, &links)
	if err != nil {
		return nil, nil
	}

	var outbounds []map[string]interface{}
	var tags []string
	names := externalNames{}
	for _, tag := range reserved {
		names[tag] = 1
	}
	parseOutbound := util.GetOutbound
	parseSub := util.GetExternalSub
	if forClash {
		parseOutbound = util.GetOutboundForClash
		parseSub = util.GetExternalSubForClash
	}

	for _, link := range links {
		switch link.Type {
		case "external":
			outbound, tag, err := parseOutbound(link.Uri, 0)
			if err == nil && outbound != nil && len(tag) > 0 {
				tag = names.claim(tag)
				(*outbound)["tag"] = tag
				outbounds = append(outbounds, *outbound)
				tags = append(tags, tag)
			}
		case "sub":
			subOutbounds, err := parseSub(link.Uri)
			if err != nil {
				logger.Warning("sub: Error getting external sub")
				continue
			}
			renamed := names.claimSubscription(subOutbounds)
			for _, outbound := range renamed {
				outbounds = append(outbounds, outbound)
				tags = append(tags, outbound["tag"].(string))
			}
		}
	}
	return outbounds, tags
}

// Imported links historically number their first duplicate with "-1".
// Reserve assigned suffixes too, including those already used verbatim.
type externalNames map[string]int

func (names externalNames) claim(tag string) string {
	name := tag
	for n := names[tag]; names[name] != 0; n++ {
		name = fmt.Sprintf("%s-%d", tag, n)
		names[tag] = n + 1
	}
	names[name] = 1
	return name
}

// A detour refers to a gateway in this source even if the gateway appears
// later or happens to share a name with a local or earlier connection.
func (names externalNames) claimSubscription(rows []map[string]any) []map[string]any {
	local := make(map[string]string)
	result := rows[:0]
	for _, row := range rows {
		tag, _ := row["tag"].(string)
		if tag == "" {
			continue
		}
		name := names.claim(tag)
		if local[tag] == "" {
			local[tag] = name
		}
		row["tag"] = name
		result = append(result, row)
	}
	for _, row := range result {
		via, _ := row["detour"].(string)
		if target := local[via]; target != "" {
			row["detour"] = target
		}
	}
	return result
}

func (s *LinkService) addClientInfo(uri string, clientInfo string) string {
	if len(clientInfo) == 0 {
		return uri
	}
	protocol := strings.Split(uri, "://")
	if len(protocol) < 2 {
		return uri
	}
	switch protocol[0] {
	case "vmess":
		var vmessJson map[string]interface{}
		config, err := util.B64StrToByte(protocol[1])
		if err != nil {
			logger.Warning("sub: Error decoding vmess content")
			return uri
		}
		err = json.Unmarshal(config, &vmessJson)
		if err != nil {
			logger.Warning("sub: Error decoding vmess content")
			return uri
		}
		// A vmess link with no "ps", or one whose "ps" is not a string, used
		// to panic here and take down the whole subscription response.
		ps, _ := vmessJson["ps"].(string)
		vmessJson["ps"] = ps + clientInfo
		result, err := json.MarshalIndent(vmessJson, "", "  ")
		if err != nil {
			logger.Warning("sub: Error decoding vmess + clientInfo content")
			return uri
		}
		return "vmess://" + util.ByteToB64Str(result)
	default:
		return uri + clientInfo
	}
}
