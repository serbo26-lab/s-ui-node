package sub

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/nodes"
	"github.com/alireza0/s-ui/service"
	"github.com/alireza0/s-ui/util"
)

type SubService struct {
	service.SettingService
	LinkService
}

func (s *SubService) GetSubs(subId string) (*string, []string, error) {
	return s.getSubs(subId, nil)
}

func (s *SubService) getSubs(subId string, transform func([]string) []string) (*string, []string, error) {
	client, err := s.getClientBySubId(subId)
	if err != nil {
		return nil, nil, err
	}
	return s.renderLinks(client, transform)
}

func (s *SubService) renderLinks(client *model.Client, transform func([]string) []string) (*string, []string, error) {
	clientInfo := ""
	subShowInfo, _ := s.SettingService.GetSubShowInfo()
	if subShowInfo {
		clientInfo = s.getClientInfo(client)
	}

	links, err := dropDisabledLinks(client.Links)
	if err != nil {
		return nil, nil, err
	}
	linksArray := s.LinkService.GetLinks(&links, "all", clientInfo)
	remote, policy, err := nodes.ClientInboundsWithPolicy(database.GetDB(), *client)
	if err != nil {
		return nil, nil, err
	}
	for _, inbound := range remote {
		linksArray = append(linksArray, util.LinkGenerator(client.Config, inbound, "", nodeRemark(&s.SettingService, client))...)
	}
	if transform != nil {
		linksArray = transform(linksArray)
	}
	result := strings.Join(linksArray, "\n")

	headers := s.getClientHeaders(client)

	subEncode, _ := s.SettingService.GetSubEncode()
	if subEncode {
		result = base64.StdEncoding.EncodeToString([]byte(result))
	}

	if !publicationCurrent(client, remote, policy) {
		return nil, nil, errNoActiveSubscription
	}
	return &result, headers, nil
}

// dropDisabledLinks removes the local links of disabled inbounds. They stay
// stored on the client so that enabling the inbound again brings them back.
func dropDisabledLinks(raw json.RawMessage) (json.RawMessage, error) {
	var disabled []string
	err := database.GetDB().Model(model.Inbound{}).Where("enable = ?", false).Pluck("tag", &disabled).Error
	if err != nil || len(disabled) == 0 {
		return raw, err
	}
	var links []Link
	if json.Unmarshal(raw, &links) != nil {
		return raw, nil
	}
	kept := links[:0]
	for _, link := range links {
		if link.Type != "local" || !slices.Contains(disabled, link.Remark) {
			kept = append(kept, link)
		}
	}
	return json.Marshal(kept)
}

func subscriptionClient(id uint) (*model.Client, error) {
	var client model.Client
	if id == 0 || database.GetDB().Where("id = ?", id).Take(&client).Error != nil || !client.HasAccessAt(time.Now().Unix()) {
		return nil, errNoActiveSubscription
	}
	return &client, nil
}

// Group publication can change without changing the client revision. Recheck
// after any external fetch, before sending direct endpoints or recording a GET.
func publicationCurrent(client *model.Client, remote []*model.Inbound, policy map[uint]bool) bool {
	if len(remote) == 0 {
		return true
	}
	if !subscriptionClientCurrent(client) {
		return false
	}
	now, err := nodes.WarpOnlyNodeIDs(database.GetDB(), client.Group)
	return err == nil && maps.Equal(policy, now)
}

// A remote list can take seconds to answer. Recheck access after the wait
// and reject a stale snapshot instead of mixing two client revisions.
func subscriptionClientCurrent(first *model.Client) bool {
	current, err := subscriptionClient(first.Id)
	if err != nil || current.Name != first.Name || current.CreatedAt != first.CreatedAt || current.Group != first.Group {
		return false
	}
	// A partial group withdrawal can advance only the assignment revision.
	if current.NodeGeneration != first.NodeGeneration || current.NodeAssignmentRevision != first.NodeAssignmentRevision {
		return false
	}
	return bytes.Equal(first.Inbounds, current.Inbounds) &&
		bytes.Equal(first.Config, current.Config) && bytes.Equal(first.Links, current.Links)
}

var errNoActiveSubscription = errors.New("no active subscription")

func (j *SubService) getClientBySubId(subId string) (*model.Client, error) {
	db := database.GetDB()
	client := &model.Client{}
	err := db.Model(model.Client{}).Where("enable = true and name = ?", subId).Where("NOT "+model.ClientDepletedSQL, time.Now().Unix()).First(client).Error
	if database.IsNotFound(err) {
		return nil, errNoActiveSubscription
	}
	if err != nil {
		return nil, err
	}
	return client, nil
}

func (s *SubService) getClientHeaders(client *model.Client) []string {
	updateInterval, _ := s.SettingService.GetSubUpdates()
	return util.GetHeaders(client, updateInterval)
}

func (s *SubService) getClientInfo(c *model.Client) string {
	now := time.Now().Unix()

	var result []string
	if c.Volume > 0 && !c.QuotaReached() {
		vol := c.Volume - max(c.Up, 0) - max(c.Down, 0)
		result = append(result, fmt.Sprintf("%s%s", s.formatTraffic(vol), "📊"))
	}
	if c.Expiry > 0 {
		result = append(result, fmt.Sprintf("%d%s⏳", (c.Expiry-now)/86400, "Days"))
	}
	if len(result) > 0 {
		return " " + strings.Join(result, " ")
	} else {
		return " ♾"
	}
}

func (s *SubService) formatTraffic(trafficBytes int64) string {
	if trafficBytes < 1024 {
		return fmt.Sprintf("%.2fB", float64(trafficBytes)/float64(1))
	} else if trafficBytes < (1024 * 1024) {
		return fmt.Sprintf("%.2fKB", float64(trafficBytes)/float64(1024))
	} else if trafficBytes < (1024 * 1024 * 1024) {
		return fmt.Sprintf("%.2fMB", float64(trafficBytes)/float64(1024*1024))
	} else if trafficBytes < (1024 * 1024 * 1024 * 1024) {
		return fmt.Sprintf("%.2fGB", float64(trafficBytes)/float64(1024*1024*1024))
	} else if trafficBytes < (1024 * 1024 * 1024 * 1024 * 1024) {
		return fmt.Sprintf("%.2fTB", float64(trafficBytes)/float64(1024*1024*1024*1024))
	} else {
		return fmt.Sprintf("%.2fEB", float64(trafficBytes)/float64(1024*1024*1024*1024*1024))
	}
}
