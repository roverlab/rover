// macOS DNS gateway management for TUN mode, ported from the Electron
// implementation (electron/dns-macos.ts):
//
// When TUN mode is enabled on macOS, system DNS is pointed at 172.19.0.2 (the
// TUN interface gateway configured in kernel_config.go) so DNS queries are
// carried by sing-box through the TUN interface. When the kernel stops the
// physical network services' DNS is cleared back to DHCP.
package rover

import (
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
)

const tunDNSGateway = "172.19.0.2"

// physicalNetworkServices matches Electron's PHYSICAL_SERVICE_NAMES whitelist:
// real hardware services only, so VPN/TUN virtual services are left alone.
var physicalNetworkServices = []string{
	"Wi-Fi",
	"Ethernet",
	"USB 10/100/1000 LAN",
	"USB 10/100/1000 LAN 2",
	"USB-C 10/100/1000 LAN",
	"Thunderbolt Ethernet",
	"Ethernet 1",
	"Ethernet 2",
	"Ethernet 3",
	"Ethernet 4",
	"Ethernet 5",
	"Ethernet 6",
	"Ethernet 7",
	"Ethernet 8",
}

type dnsBackupEntry struct {
	service    string
	dnsServers []string
}

var macosDNSState = struct {
	sync.Mutex
	backup []dnsBackupEntry
}{}

// macOSDNSPlatform reports whether system DNS gateway management applies.
// Tests override it to exercise the flow on other platforms.
var macOSDNSPlatform = func() bool { return runtime.GOOS == "darwin" }

// runNetworkSetup executes networksetup and returns its combined output.
// Tests override it with a fake command runner.
var runNetworkSetup = func(args ...string) (string, error) {
	cmd := exec.Command("networksetup", args...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func isPhysicalNetworkService(service string) bool {
	for _, name := range physicalNetworkServices {
		if name == service {
			return true
		}
	}
	return false
}

// listMacOSNetworkServices lists enabled network services. The first line of
// networksetup output is a header note and lines prefixed with "*" are disabled.
func listMacOSNetworkServices() []string {
	out, err := runNetworkSetup("-listallnetworkservices")
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) <= 1 {
		return nil
	}
	services := []string{}
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "*") {
			continue
		}
		services = append(services, line)
	}
	return services
}

// listMacOSPhysicalServices filters networksetup services down to the
// physical interface whitelist.
func listMacOSPhysicalServices() []string {
	all := listMacOSNetworkServices()
	physical := []string{}
	for _, service := range all {
		if isPhysicalNetworkService(service) {
			physical = append(physical, service)
		}
	}
	return physical
}

var macosIPv6Pattern = regexp.MustCompile(`^([0-9a-fA-F]{0,4}:){2,7}[0-9a-fA-F]{0,4}$`)

func isValidMacOSIP(ip string) bool {
	octets := strings.Split(ip, ".")
	if len(octets) == 4 {
		for _, octet := range octets {
			if octet == "" || len(octet) > 3 {
				return false
			}
			for i := 0; i < len(octet); i++ {
				if octet[i] < '0' || octet[i] > '9' {
					return false
				}
			}
			num, _ := strconv.Atoi(octet)
			if num > 255 {
				return false
			}
		}
		return true
	}
	return macosIPv6Pattern.MatchString(ip)
}

// parseMacOSDNSServers parses `networksetup -getdnsservers` output. When no
// static DNS is configured macOS prints "There aren't any DNS servers set on ...".
func parseMacOSDNSServers(output string) []string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	if len(lines) > 0 && strings.Contains(lines[0], "aren't any DNS servers") {
		return nil
	}
	servers := []string{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" && isValidMacOSIP(line) {
			servers = append(servers, line)
		}
	}
	return servers
}

func getMacOSDNSServers(service string) []string {
	out, err := runNetworkSetup("-getdnsservers", service)
	if err != nil {
		return nil
	}
	return parseMacOSDNSServers(out)
}

// setMacOSDNSServers sets DNS for one service. An empty list restores DHCP.
func setMacOSDNSServers(service string, servers []string) bool {
	args := []string{"-setdnsservers", service}
	if len(servers) == 0 {
		args = append(args, "empty")
	} else {
		args = append(args, servers...)
	}
	_, err := runNetworkSetup(args...)
	return err == nil
}

// setMacOSTunDNS backs up current physical service DNS and points it at the
// TUN gateway (172.19.0.2). Mirrors Electron setTunDns.
func setMacOSTunDNS() bool {
	if !macOSDNSPlatform() {
		return true
	}
	services := listMacOSPhysicalServices()
	if len(services) == 0 {
		return false
	}
	macosDNSState.Lock()
	defer macosDNSState.Unlock()
	macosDNSState.backup = nil
	success := 0
	for _, service := range services {
		current := getMacOSDNSServers(service)
		macosDNSState.backup = append(macosDNSState.backup, dnsBackupEntry{service: service, dnsServers: current})
		if setMacOSDNSServers(service, []string{tunDNSGateway}) {
			success++
		}
	}
	return success > 0
}

// restoreMacOSDNS restores the backed-up DNS servers. Mirrors Electron restoreDns.
func restoreMacOSDNS() bool {
	if !macOSDNSPlatform() {
		return true
	}
	macosDNSState.Lock()
	defer macosDNSState.Unlock()
	if len(macosDNSState.backup) == 0 {
		return true
	}
	success := 0
	for _, entry := range macosDNSState.backup {
		if setMacOSDNSServers(entry.service, entry.dnsServers) {
			success++
		}
	}
	count := len(macosDNSState.backup)
	macosDNSState.backup = nil
	return success == count
}

// clearMacOSDNS clears DNS on physical services back to DHCP and drops the
// backup. Mirrors Electron clearAllDns.
func clearMacOSDNS() bool {
	if !macOSDNSPlatform() {
		return true
	}
	services := listMacOSPhysicalServices()
	macosDNSState.Lock()
	defer macosDNSState.Unlock()
	success := 0
	for _, service := range services {
		if setMacOSDNSServers(service, nil) {
			success++
		}
	}
	macosDNSState.backup = nil
	return success == len(services)
}

// clearMacOSDNSBackup drops the backup without restoring DNS.
func clearMacOSDNSBackup() {
	macosDNSState.Lock()
	macosDNSState.backup = nil
	macosDNSState.Unlock()
}

// isMacOSDNSModified reports whether a backup from setMacOSTunDNS is held.
func isMacOSDNSModified() bool {
	macosDNSState.Lock()
	defer macosDNSState.Unlock()
	return len(macosDNSState.backup) > 0
}

// macOSSystemDNSUsesTunGateway reports whether any physical service already
// points at the TUN gateway (for example a kernel kept alive across restarts).
func macOSSystemDNSUsesTunGateway() bool {
	for _, service := range listMacOSPhysicalServices() {
		for _, server := range getMacOSDNSServers(service) {
			if server == tunDNSGateway {
				return true
			}
		}
	}
	return false
}

// applyMacOSTunDNS mirrors Electron startSingbox: after a TUN kernel starts on
// macOS, point the physical network service DNS at the sing-box TUN gateway.
func applyMacOSTunDNS(state *appState) {
	if !macOSDNSPlatform() || state == nil || state.db == nil || state.testMode {
		return
	}
	if state.db.Setting("dashboard-tun-mode", "false") != "true" {
		return
	}
	if !setMacOSTunDNS() {
		appendAppEvent(state, "warn", "DNS", "设置 macOS TUN DNS ("+tunDNSGateway+") 失败")
		return
	}
	appendAppEvent(state, "info", "DNS", "macOS TUN DNS 已设置为 "+tunDNSGateway)
}

// clearMacOSTunDNS mirrors Electron stopSingbox/core:stop: before a kernel that
// may have owned the TUN DNS gateway stops on macOS, reset physical service DNS
// to DHCP. When TUN was never involved the configured DNS is left untouched.
func clearMacOSTunDNS(state *appState) {
	if !macOSDNSPlatform() || state == nil || state.testMode {
		return
	}
	tunSetting := state.db != nil && state.db.Setting("dashboard-tun-mode", "false") == "true"
	if !tunSetting && !isMacOSDNSModified() && !macOSSystemDNSUsesTunGateway() {
		return
	}
	if !clearMacOSDNS() {
		appendAppEvent(state, "warn", "DNS", "清除 macOS TUN DNS 失败")
		return
	}
	appendAppEvent(state, "info", "DNS", "macOS 系统 DNS 已恢复为 DHCP")
}
