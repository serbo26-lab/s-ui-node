package nodes

import (
	"context"
	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
)

func reconcileAll(ctx context.Context) {
	var ids []uint
	if database.GetDB().Model(&model.Node{}).Order("id").Pluck("id", &ids).Error == nil {
		runNodeWork(ctx, ids, 4, Reconcile)
	}
}
