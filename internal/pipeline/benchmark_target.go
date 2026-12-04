package pipeline

// ValidateBenchmarkTarget checks the host and port shape before a task is
// handed to a probe. The probe must still resolve DNS, reject non-public
// addresses, and pin the TCP dial to a validated IP.
func ValidateBenchmarkTarget(host string, port int) bool {
	return validConfigHost(host) && port >= 1 && port <= 65535
}
