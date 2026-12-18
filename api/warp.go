package api

import (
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
	routes.POST("/register", func(c *gin.Context) {
		var input struct {
			Client  uint `json:"client"`
			Profile uint `json:"profile"`
			Manual  bool `json:"manual"`
		}
		if decodeWarp(c, &input) {
			jsonObj(c, nil, warp.Request(database.GetDB(), input.Client, input.Profile, input.Manual))
		}
	})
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
	jsonObj(c, gin.H{"profiles": profiles, "defaults": warp.Defaults(), "servers": warp.Servers()}, err)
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
