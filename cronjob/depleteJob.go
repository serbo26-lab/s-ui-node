package cronjob

import (
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/logger"
	"github.com/alireza0/s-ui/service"
)

type DepleteJob struct {
	service.ClientService
	service.InboundService
	nextMaintenance time.Time
}

func NewDepleteJob() *DepleteJob {
	return &DepleteJob{nextMaintenance: time.Now().Add(time.Minute)}
}

func (s *DepleteJob) Run() {
	// The cron chain skips overlapping runs. Only enter the write transaction
	// when access has ended or the regular reset scan is due.
	now := time.Now()
	maintenance := !now.Before(s.nextMaintenance)
	if !maintenance {
		due, err := s.ClientService.HasDepletedClients(now.Unix())
		if err != nil {
			logger.Warning("Check depleted users failed: ", err)
			return
		}
		if !due {
			return
		}
	}
	inboundIds, err := s.ClientService.DepleteClients()
	if err != nil {
		logger.Warning("Disable depleted users failed: ", err)
		return
	}
	if maintenance {
		s.nextMaintenance = now.Add(time.Minute)
	}
	if len(inboundIds) > 0 {
		err := s.InboundService.UpdateInboundsUsers(database.GetDB(), inboundIds)
		if err != nil {
			logger.Error("unable to update inbound users: ", err)
		}
	}
}
