package environment

import (
	"os"
	"strings"
)

// TimeZone is the name of this computer's time zone, such as Europe/Berlin, for a container,
// whose own is UTC. It is "" where the system keeps no such name, as on Windows.
func TimeZone() string {
	to, _ := os.Readlink("/etc/localtime")
	_, name, _ := strings.Cut(to, "zoneinfo/")
	return name
}
