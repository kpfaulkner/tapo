package autostart

import (
	"os"
	"path/filepath"
)

// Supported says whether this system can start programs at login.
const Supported = true

func agentNamed(name string) (agent, error) {
	home, err := os.UserHomeDir()
	return agent{dir: filepath.Join(home, "Library", "LaunchAgents"), label: name}, err
}

// Get returns the command stored under name, split into its arguments, or nil if
// there is none.
func Get(name string) ([]string, error) {
	a, err := agentNamed(name)
	if err != nil {
		return nil, err
	}
	return a.get()
}

// Set stores the command to run at login.
func Set(name string, command []string) error {
	a, err := agentNamed(name)
	if err != nil {
		return err
	}
	return a.set(command)
}

// Remove removes the command, if there is one.
func Remove(name string) error {
	a, err := agentNamed(name)
	if err != nil {
		return err
	}
	return a.remove()
}
