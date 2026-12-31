package web

import (
	"database/sql"
	"errors"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jusoaresg/gorgon/config"
	filterProfileModel "github.com/jusoaresg/gorgon/internal/filter_profile/model"
	filterProfileRepository "github.com/jusoaresg/gorgon/internal/filter_profile/repository"
	filterSettingsRepository "github.com/jusoaresg/gorgon/internal/filter_settings/repository"
	"github.com/jusoaresg/gorgon/internal/health"
	showSettingsRepository "github.com/jusoaresg/gorgon/internal/show_settings/repository"
	"github.com/jusoaresg/gorgon/pkg/schemas/dtos"
	"github.com/jusoaresg/gorgon/utils"
	"github.com/labstack/echo/v4"
)

type AddShowConfigData struct {
	Show                   *dtos.ShowDto
	Network                string
	ShowPath               string
	HasDiskInfo            bool
	DiskFreeBytes          uint64
	Profiles               []filterProfileModel.FilterProfile
	DefaultFilterProfileID *int64
}

func (h *Handler) buildAddShowConfigData(show *dtos.ShowDto) AddShowConfigData {
	data := AddShowConfigData{
		Show:    show,
		Network: show.NetworkName(),
	}

	if cfg, err := config.LoadConfig(); err == nil && cfg != nil {
		showsFolder := strings.TrimSpace(cfg.ShowsFolder)
		if showsFolder != "" {
			resolvedShowsFolder := showsFolder
			if !filepath.IsAbs(resolvedShowsFolder) && config.BaseDir != "" {
				resolvedShowsFolder = filepath.Join(config.BaseDir, resolvedShowsFolder)
			}

			if show != nil && strings.TrimSpace(show.Name) != "" {
				if p, pathErr := utils.ShowFolderPath(resolvedShowsFolder, show.Name); pathErr == nil {
					data.ShowPath = p
				}
			}
			if data.ShowPath == "" {
				if abs, absErr := filepath.Abs(resolvedShowsFolder); absErr == nil {
					data.ShowPath = abs
				} else {
					data.ShowPath = resolvedShowsFolder
				}
			}

			disk := health.CheckDiskUsage("Shows", showsFolder, config.BaseDir)
			if disk.Error == "" && disk.TotalBytes > 0 {
				data.HasDiskInfo = true
				data.DiskFreeBytes = disk.FreeBytes
			}
		}
	}

	if h.DB != nil {
		profileRepo := filterProfileRepository.NewFilterProfileRepository(h.DB)
		if profiles, err := profileRepo.List(); err == nil {
			data.Profiles = profiles
		}

		settingsRepo := filterSettingsRepository.NewFilterSettingsRepository(h.DB)
		if filterSettings, err := settingsRepo.Get(); err == nil && filterSettings.DefaultFilterProfileID != nil {
			defaultID := *filterSettings.DefaultFilterProfileID
			for _, p := range data.Profiles {
				if p.ID == defaultID {
					idCopy := defaultID
					data.DefaultFilterProfileID = &idCopy
					break
				}
			}
		}
	}

	return data
}

func (h *Handler) parseSelectedFilterProfile(raw string) (*int64, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}

	profileID, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || profileID <= 0 {
		return nil, echo.NewHTTPError(http.StatusBadRequest, "Invalid filter profile")
	}

	if h.DB != nil {
		profileRepo := filterProfileRepository.NewFilterProfileRepository(h.DB)
		if _, _, err := profileRepo.GetByID(profileID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, echo.NewHTTPError(http.StatusBadRequest, "Selected filter profile was not found")
			}
			return nil, err
		}
	}

	return &profileID, nil
}

func (h *Handler) applySelectedFilterProfile(showID int64, profileID int64) error {
	if h.DB == nil {
		return nil
	}
	showSettingsRepo := showSettingsRepository.NewShowSettingsRepository(h.DB)
	settings, err := showSettingsRepo.GetByShowID(showID)
	if err != nil {
		return err
	}
	settings.FilterProfileID = &profileID
	return showSettingsRepo.Upsert(settings)
}
