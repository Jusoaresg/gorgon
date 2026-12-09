package schema

import (
	"github.com/jusoaresg/gorgon/internal/filter"
	showSettingsModel "github.com/jusoaresg/gorgon/internal/show_settings/model"
)

type ShowSettingsDto struct {
	FilterProfileID *int64                 `json:"filter_profile_id"`
	ShowType        string                 `json:"show_type"`
	UseAliases      bool                   `json:"use_aliases"`
	OnlyLatin       bool                   `json:"only_latin"`
	SearchPatterns  []string               `json:"search_patterns"`
	SeasonMappings  []filter.SeasonMapping `json:"season_mappings"`
}

func ToShowSettingsDto(settings showSettingsModel.ShowSettings, searchPatterns []string, seasonMappings ...[]filter.SeasonMapping) ShowSettingsDto {
	if searchPatterns == nil {
		searchPatterns = []string{}
	}
	var mappings []filter.SeasonMapping
	if len(seasonMappings) > 0 && seasonMappings[0] != nil {
		mappings = seasonMappings[0]
	} else {
		mappings = []filter.SeasonMapping{}
	}
	showType := settings.ShowType
	if showType == "" {
		showType = showSettingsModel.ShowTypeStandard
	}
	return ShowSettingsDto{
		FilterProfileID: settings.FilterProfileID,
		ShowType:        showType,
		UseAliases:      settings.UseAliases,
		OnlyLatin:       settings.OnlyLatin,
		SearchPatterns:  searchPatterns,
		SeasonMappings:  mappings,
	}
}

