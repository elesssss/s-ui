package service

import (
	"errors"
	"fmt"
	"os"
	"sync/atomic"
	"time"

	"github.com/alireza0/s-ui/database"
	"github.com/alireza0/s-ui/database/model"
	"github.com/alireza0/s-ui/logger"
	"gorm.io/gorm"
)

// All operations on pendingInbounds run under lifecycleMu. Keep only IDs
// and tags, never a stale copy of the credentials from a failed apply.
var pendingInbounds = make(map[uint]string)
var applyFailed atomic.Bool
var nextInboundRetry time.Time

type inboundChange struct {
	id      uint
	oldTag  string
	deleted bool
}

func queueInbound(id uint, tag string) {
	pendingInbounds[id] = tag
	nextInboundRetry = time.Now().Add(startCooldown)
	applyFailed.Store(true)
}

func clearPendingInbound(id uint) {
	delete(pendingInbounds, id)
	applyFailed.Store(len(pendingInbounds) > 0)
	if len(pendingInbounds) == 0 {
		nextInboundRetry = time.Time{}
	}
}

func (s *InboundService) removeLive(tag string) error {
	box := corePtr.GetInstance()
	if tag == "" || box == nil {
		return nil
	}
	err := corePtr.RemoveInbound(tag)
	box.SessionTracker().CloseByInbound(tag)
	if errors.Is(err, os.ErrInvalid) {
		return nil
	}
	return err
}

func (s *InboundService) applyChange(change inboundChange) error {
	if corePtr.GetInstance() == nil {
		return nil
	}
	if err := s.removeLive(change.oldTag); err != nil {
		_ = corePtr.Stop()
		return err
	}
	if change.deleted {
		clearPendingInbound(change.id)
		return nil
	}
	return s.installInbound(change.id)
}

func (s *InboundService) installInbound(id uint) (err error) {
	db := database.GetDB()
	var in model.Inbound
	defer func() {
		if err != nil {
			queueInbound(id, in.Tag)
		} else {
			clearPendingInbound(id)
		}
	}()
	err = db.Preload("Tls").First(&in, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil || !in.Enable {
		return err
	}
	if in.Type == "l2tp" {
		if err := validateL2TP(&in, in.Options); err != nil {
			return fmt.Errorf("inbound %q: %w", in.Tag, err)
		}
	}
	cfg, err := in.MarshalJSON()
	if err != nil {
		return err
	}
	cfg, err = s.addUsers(db, cfg, id, in.Type)
	if err != nil {
		return err
	}
	if err = corePtr.AddInbound(cfg); err != nil {
		return fmt.Errorf("inbound %q: %w", in.Tag, err)
	}
	return nil
}

func (s *InboundService) recoverInbounds() error {
	db := database.GetDB()
	for _, tag := range corePtr.UnhealthyInbounds() {
		var row model.Inbound
		if err := db.Select("id").Where("tag = ?", tag).First(&row).Error; err != nil {
			return err
		}
		pendingInbounds[row.Id] = tag
	}
	applyFailed.Store(len(pendingInbounds) > 0)
	if time.Now().Before(nextInboundRetry) {
		return nil
	}
	var failed error
	for id := range pendingInbounds {
		var row model.Inbound
		err := db.Select("tag").First(&row, id).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			clearPendingInbound(id)
			continue
		}
		if err != nil {
			return err
		}
		if err = s.removeLive(row.Tag); err == nil {
			err = s.installInbound(id)
		}
		if err != nil {
			queueInbound(id, row.Tag)
			logger.Error("inbound recovery failed: ", err)
			failed = errors.Join(failed, err)
		}
	}
	applyFailed.Store(len(pendingInbounds) > 0)
	return failed
}
