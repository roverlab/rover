package rover

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

type fakeNetworkSetup struct {
	listLines []string
	dns       map[string][]string
	failSet   map[string]bool
	commands  [][]string
}

func newFakeNetworkSetup() *fakeNetworkSetup {
	return &fakeNetworkSetup{
		listLines: []string{
			"An asterisk (*) denotes that a network service is disabled.",
			"Wi-Fi",
			"Ethernet",
			"*Bluetooth PAN",
			"Thunderbolt Bridge",
			"USB 10/100/1000 LAN",
		},
		dns:     map[string][]string{},
		failSet: map[string]bool{},
	}
}

func (f *fakeNetworkSetup) run(args ...string) (string, error) {
	f.commands = append(f.commands, append([]string{}, args...))
	if len(args) == 0 {
		return "", errors.New("missing command")
	}
	switch args[0] {
	case "-listallnetworkservices":
		return strings.Join(f.listLines, "\n") + "\n", nil
	case "-getdnsservers":
		service := args[1]
		if servers := f.dns[service]; len(servers) > 0 {
			return strings.Join(servers, "\n") + "\n", nil
		}
		return "There aren't any DNS servers set on " + service + ".\n", nil
	case "-setdnsservers":
		service := args[1]
		if f.failSet[service] {
			return "", errors.New("operation not permitted")
		}
		if len(args) == 3 && args[2] == "empty" {
			delete(f.dns, service)
			return "", nil
		}
		f.dns[service] = append([]string{}, args[2:]...)
		return "", nil
	}
	return "", errors.New("unexpected networksetup command")
}

func withFakeMacOSDNS(t *testing.T, fake *fakeNetworkSetup) {
	t.Helper()
	previousPlatform := macOSDNSPlatform
	previousRun := runNetworkSetup
	macOSDNSPlatform = func() bool { return true }
	runNetworkSetup = fake.run
	clearMacOSDNSBackup()
	t.Cleanup(func() {
		macOSDNSPlatform = previousPlatform
		runNetworkSetup = previousRun
		clearMacOSDNSBackup()
	})
}

func TestMacOSIPValidationAndOutputParsing(t *testing.T) {
	for _, ip := range []string{"8.8.8.8", "255.255.255.255", "2001:4860:4860::8888", "::1"} {
		if !isValidMacOSIP(ip) {
			t.Fatalf("expected valid IP: %s", ip)
		}
	}
	for _, ip := range []string{"", "256.1.1.1", "1.2.3", "8.8.8.x", "192.168.1.1/24"} {
		if isValidMacOSIP(ip) {
			t.Fatalf("expected invalid IP: %s", ip)
		}
	}
	if servers := parseMacOSDNSServers("There aren't any DNS servers set on Wi-Fi.\n"); servers != nil {
		t.Fatalf("expected DHCP message to yield no servers, got %v", servers)
	}
	parsed := parseMacOSDNSServers("8.8.8.8\n2001:4860:4860::8888\nnot-an-ip\n")
	if !reflect.DeepEqual(parsed, []string{"8.8.8.8", "2001:4860:4860::8888"}) {
		t.Fatalf("unexpected parsed servers: %v", parsed)
	}
}

func TestMacOSListPhysicalServicesFiltersWhitelist(t *testing.T) {
	fake := newFakeNetworkSetup()
	withFakeMacOSDNS(t, fake)
	got := listMacOSPhysicalServices()
	want := []string{"Wi-Fi", "Ethernet", "USB 10/100/1000 LAN"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("physical services = %v, want %v", got, want)
	}
}

func TestMacOSSetTunDNSSetsGatewayAndRestores(t *testing.T) {
	fake := newFakeNetworkSetup()
	fake.dns["Wi-Fi"] = []string{"8.8.8.8", "1.1.1.1"}
	withFakeMacOSDNS(t, fake)

	if !setMacOSTunDNS() {
		t.Fatal("setMacOSTunDNS returned false")
	}
	if !isMacOSDNSModified() {
		t.Fatal("expected DNS backup to be recorded")
	}
	for _, service := range []string{"Wi-Fi", "Ethernet", "USB 10/100/1000 LAN"} {
		if !reflect.DeepEqual(fake.dns[service], []string{"172.19.0.2"}) {
			t.Fatalf("%s DNS = %v, want 172.19.0.2", service, fake.dns[service])
		}
	}
	// Virtual/unlisted services must never be touched.
	if _, touched := fake.dns["Thunderbolt Bridge"]; touched {
		t.Fatal("non-whitelisted service was modified")
	}

	if !restoreMacOSDNS() {
		t.Fatal("restoreMacOSDNS returned false")
	}
	if isMacOSDNSModified() {
		t.Fatal("backup should be cleared after restore")
	}
	if !reflect.DeepEqual(fake.dns["Wi-Fi"], []string{"8.8.8.8", "1.1.1.1"}) {
		t.Fatalf("Wi-Fi DNS not restored: %v", fake.dns["Wi-Fi"])
	}
	if _, ok := fake.dns["Ethernet"]; ok {
		t.Fatalf("Ethernet should be restored to DHCP (empty), got %v", fake.dns["Ethernet"])
	}
}

func TestMacOSClearDNSSetsEmptyAndClearsBackup(t *testing.T) {
	fake := newFakeNetworkSetup()
	fake.dns["Wi-Fi"] = []string{"8.8.8.8"}
	withFakeMacOSDNS(t, fake)

	if !setMacOSTunDNS() {
		t.Fatal("setMacOSTunDNS returned false")
	}
	if !clearMacOSDNS() {
		t.Fatal("clearMacOSDNS returned false")
	}
	if isMacOSDNSModified() {
		t.Fatal("backup should be cleared after clear")
	}
	for _, service := range []string{"Wi-Fi", "Ethernet", "USB 10/100/1000 LAN"} {
		if servers, ok := fake.dns[service]; ok {
			t.Fatalf("%s should be DHCP/empty after clear, got %v", service, servers)
		}
	}
	sawEmpty := false
	for _, command := range fake.commands {
		if len(command) == 3 && command[0] == "-setdnsservers" && command[1] == "Wi-Fi" && command[2] == "empty" {
			sawEmpty = true
		}
	}
	if !sawEmpty {
		t.Fatal("expected networksetup -setdnsservers Wi-Fi empty")
	}
}

func TestMacOSSetTunDNSPartialFailureStillSucceeds(t *testing.T) {
	fake := newFakeNetworkSetup()
	fake.failSet["Wi-Fi"] = true
	withFakeMacOSDNS(t, fake)

	if !setMacOSTunDNS() {
		t.Fatal("partial success should still report handled")
	}
	if fake.dns["Wi-Fi"] != nil {
		t.Fatalf("failed service should keep original DNS, got %v", fake.dns["Wi-Fi"])
	}
	if !reflect.DeepEqual(fake.dns["Ethernet"], []string{"172.19.0.2"}) {
		t.Fatalf("Ethernet DNS = %v, want 172.19.0.2", fake.dns["Ethernet"])
	}
}

func TestMacOSSetTunDNSDetectsExistingGateway(t *testing.T) {
	fake := newFakeNetworkSetup()
	fake.dns["Wi-Fi"] = []string{"172.19.0.2"}
	withFakeMacOSDNS(t, fake)

	if !macOSSystemDNSUsesTunGateway() {
		t.Fatal("expected existing TUN gateway DNS to be detected")
	}
	delete(fake.dns, "Wi-Fi")
	if macOSSystemDNSUsesTunGateway() {
		t.Fatal("DHCP DNS must not be reported as TUN gateway")
	}
}

func TestMacOSDNSSkippedOnOtherPlatforms(t *testing.T) {
	fake := newFakeNetworkSetup()
	previousPlatform := macOSDNSPlatform
	previousRun := runNetworkSetup
	macOSDNSPlatform = func() bool { return false }
	runNetworkSetup = fake.run
	t.Cleanup(func() {
		macOSDNSPlatform = previousPlatform
		runNetworkSetup = previousRun
	})

	if !setMacOSTunDNS() || !restoreMacOSDNS() || !clearMacOSDNS() {
		t.Fatal("non-darwin operations should be no-ops returning true")
	}
	if len(fake.commands) != 0 {
		t.Fatalf("non-darwin should not call networksetup, got %v", fake.commands)
	}
	if isMacOSDNSModified() {
		t.Fatal("backup should stay empty on non-darwin")
	}
}
