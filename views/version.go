package views

import "runtime/debug"

// Release builds set these at link time.
var version, commit string

func buildVersion() string {
	info, _ := debug.ReadBuildInfo()
	return formatBuildVersion(version, commit, info)
}

func formatBuildVersion(label, revision string, info *debug.BuildInfo) string {
	if label == "" {
		label = "dev"
	}

	modified := false
	if revision == "" && info != nil {
		for _, setting := range info.Settings {
			switch setting.Key {
			case "vcs.revision":
				revision = setting.Value
			case "vcs.modified":
				modified = setting.Value == "true"
			}
		}
	}
	if revision == "" {
		return label
	}
	revision = revision[:min(7, len(revision))]
	if modified {
		revision += ", modified"
	}
	return label + " (" + revision + ")"
}
