package config

import (
	"os"

	"github.com/mieubrisse/stacktrace"
)

// IsFirstRun returns true if setup has never been completed. It looks for the
// config directory, which only setup creates, whether or not a config repo was cloned: a command that fails before setup
// leaves the agenc directory itself behind.
func IsFirstRun(agencDirpath string) (bool, error) {
	configDirpath := GetConfigDirpath(agencDirpath)
	_, err := os.Stat(configDirpath)
	if err == nil {
		return false, nil
	}
	if os.IsNotExist(err) {
		return true, nil
	}
	return false, stacktrace.Propagate(err, "failed to stat config directory '%s'", configDirpath)
}
