package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/warp"
	"github.com/gin-gonic/gin"
	"golang.zx2c4.com/wireguard/wgctrl/wgtypes"
	"gorm.io/gorm"
)

func registerWarpRoutes(g *gin.RouterGroup) {
	routes := g.Group("/warp")
	routes.Use(func(c *gin.Context) { c.Header("Cache-Control", "no-store") })
	routes.GET("/profiles", warpProfiles)
	routes.GET("/delay", func(c *gin.Context) {
		delay, err := warp.GatewayDelay(c.Request.Context(), database.GetDB(), warpID(c, "profile"))
		jsonObj(c, gin.H{"OK": err == nil, "Delay": delay}, nil)
	})
	routes.GET("/policy", func(c *gin.Context) {
		policy, err := warp.ReadRegistrationPolicy(database.GetDB())
		jsonObj(c, policy, err)
	})
	routes.POST("/policy", saveWarpPolicy)
	routes.POST("/save", saveWarpProfile)
	routes.POST("/delete", deleteWarpProfile)
	routes.GET("/status", func(c *gin.Context) {
		s, err := warp.ReadStatus(database.GetDB(), warpID(c, "client"))
		jsonObj(c, s, err)
	})
	routes.GET("/detail", func(c *gin.Context) {
		d, err := warp.Detail(database.GetDB(), warpID(c, "client"), warpID(c, "profile"), warpID(c, "number"))
		if err != nil {
			jsonObj(c, nil, err)
			return
		}
		key, err := wgtypes.ParseKey(d.PrivateKey)
		jsonObj(c, struct {
			*warp.Credentials
			PublicKey string `json:"public_key"`
		}{d, key.PublicKey().String()}, err)
	})
	routes.POST("/register", requestWarpRegistration)
	routes.POST("/revoke", func(c *gin.Context) {
		var command warp.RevokeCommand
		if decodeWarp(c, &command) {
			jsonObj(c, nil, warp.QueueRevocation(database.GetDB(), command))
		}
	})
}

func saveWarpPolicy(c *gin.Context) {
	var input struct {
		ByIP       *bool           `json:"by_ip"`
		FixedCount json.RawMessage `json:"fixed_count"`
	}
	if !decodeWarp(c, &input) {
		return
	}
	if input.ByIP == nil {
		pureJsonMsg(c, false, "warp_invalid")
		return
	}
	if input.FixedCount == nil {
		jsonObj(c, nil, warp.SetIPLimitMode(database.GetDB(), *input.ByIP))
		return
	}
	policy := warp.RegistrationPolicy{ByIP: *input.ByIP}
	if json.Unmarshal(input.FixedCount, &policy.FixedCount) != nil {
		pureJsonMsg(c, false, "warp_invalid")
		return
	}
	jsonObj(c, nil, warp.SetRegistrationPolicy(database.GetDB(), policy))
}

func requestWarpRegistration(c *gin.Context) {
	var input struct {
		Client    uint            `json:"client"`
		Profile   uint            `json:"profile"`
		Manual    bool            `json:"manual"`
		RetryPlan json.RawMessage `json:"retryPlan"`
	}
	if !decodeWarp(c, &input) {
		return
	}
	db := database.GetDB()
	// Only omission selects the legacy contract. Never fall back on null,
	// an empty list or a malformed confirmation.
	if input.RetryPlan == nil {
		jsonObj(c, nil, warp.Request(db, input.Client, input.Profile, input.Manual))
		return
	}
	plan := decodeRetryPlan(input.RetryPlan)
	if input.Manual || len(plan) == 0 {
		pureJsonMsg(c, false, "warp_invalid")
		return
	}
	err := warp.RetryIfCurrent(db, input.Client, input.Profile, plan)
	if errors.Is(err, warp.ErrRetryChanged) {
		pureJsonMsg(c, false, warp.ErrRetryChanged.Error())
		return
	}
	jsonObj(c, nil, err)
}

func decodeRetryPlan(data json.RawMessage) []warp.RetrySlot {
	var slots []struct {
		Number    uint   `json:"number"`
		Uncertain *bool  `json:"uncertain"`
		Revision  string `json:"revision"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&slots) != nil {
		return nil
	}
	plan := make([]warp.RetrySlot, len(slots))
	for i, slot := range slots {
		if slot.Number == 0 || slot.Uncertain == nil {
			return nil
		}
		plan[i] = warp.RetrySlot{Number: slot.Number, Uncertain: *slot.Uncertain, Revision: slot.Revision}
	}
	return plan
}

func warpID(c *gin.Context, name string) uint {
	n, err := strconv.ParseUint(c.Query(name), 10, 32)
	if err != nil {
		return 0
	}
	return uint(n)
}

func decodeWarp(c *gin.Context, value any) bool {
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(value) != nil || d.Decode(new(any)) != io.EOF {
		jsonObj(c, nil, errors.New("warp_invalid"))
		return false
	}
	return true
}

func warpProfiles(c *gin.Context) {
	profiles := []model.WarpProfile{}
	err := database.GetDB().Order("id").Find(&profiles).Error
	jsonObj(c, gin.H{
		"profiles": profiles, "defaults": warp.Defaults(), "servers": warp.Servers(),
		"supports_initial_packets": true,
		"supports_i1_modes":        true,
		"i1_generators":            warp.InitialGenerators(),
	}, err)
}

func saveWarpProfile(c *gin.Context) {
	var p warp.Profile
	if !decodeWarp(c, &p) {
		return
	}
	err := database.GetDB().Transaction(func(tx *gorm.DB) error { return warp.SaveProfile(tx, p) })
	jsonObj(c, nil, err)
}

func deleteWarpProfile(c *gin.Context) {
	var p struct {
		ID uint `json:"id"`
	}
	if !decodeWarp(c, &p) {
		return
	}
	err := database.GetDB().Transaction(func(tx *gorm.DB) error { return warp.DeleteProfile(tx, p.ID) })
	jsonObj(c, nil, err)
}
