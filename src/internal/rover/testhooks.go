package rover

import (
	"context"
	"strconv"
	"time"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/store"
)

// UseTestState points the TSX handlers at an isolated test database and returns
// a function restoring the previous state. The root package's TestMain uses it
// so the generated TSX tests and the Go tests share one throwaway database.
func UseTestState(db *store.Store, templates []store.Template) func() {
	mu.Lock()
	previous := active
	active = &appState{db: db, templates: templates, testMode: true}
	mu.Unlock()
	return func() {
		mu.Lock()
		active = previous
		mu.Unlock()
	}
}

// TestApp is a handle over one isolated test state. The root package keeps the
// Go integration tests so `nsgo test -target` runs them; these methods let
// those tests configure the state and call backend operations without reaching
// into the package's unexported appState.
type TestApp struct {
	DB        *store.Store
	Templates []store.Template
	state     *appState
	restore   func()
}

// NewTestApp installs a fresh test state for the test's database.
func NewTestApp(db *store.Store, templates []store.Template) *TestApp {
	state := &appState{db: db, templates: templates, testMode: true}
	mu.Lock()
	previous := active
	active = state
	mu.Unlock()
	return &TestApp{
		DB:        db,
		Templates: templates,
		state:     state,
		restore: func() {
			mu.Lock()
			active = previous
			mu.Unlock()
		},
	}
}

// Restore puts the previous app state back.
func (a *TestApp) Restore() {
	if a.restore != nil {
		a.restore()
		a.restore = nil
	}
}

func (a *TestApp) SetConfigPath(path string)             { a.state.configPath = path }
func (a *TestApp) ConfigPath() string                    { return a.state.configPath }
func (a *TestApp) SetTestMode(enabled bool)              { a.state.testMode = enabled }
func (a *TestApp) SetBinaryPath(path string)             { a.state.binaryPath = path }
func (a *TestApp) SetLogPath(path string)                { a.state.logPath = path }
func (a *TestApp) LogPath() string                       { return a.state.logPath }
func (a *TestApp) SetRuntimeContext(ctx context.Context) { a.state.runtimeCtx = ctx }
func (a *TestApp) ResetRuntimeData()                     { a.state.runtime = &runtimeData{} }
func (a *TestApp) EnableLiveDetails(ctx context.Context) {
	a.state.testLiveDetails = true
	a.state.runtimeCtx = ctx
	a.ResetRuntimeData()
}

func (a *TestApp) AddTraffic(up, down int64) { a.state.runtime.addTraffic(up, down) }

func (a *TestApp) RuntimePage() string {
	r := a.state.runtime
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.activePage
}
func (a *TestApp) SetSkipServiceProbe(skip bool) { a.state.skipServiceProbe = skip }
func (a *TestApp) DetachKernel()                 { detachPortKernel(a.state) }

func (a *TestApp) GenerateKernelConfig() (map[string]any, error) {
	return generateKernelConfig(a.state)
}
func (a *TestApp) Config(scene string) (string, error)       { return appConfig(scene) }
func (a *TestApp) ApplyTemplate(name string) (string, error) { return applyTemplate(name) }
func (a *TestApp) ServiceInstalled() (bool, error)           { return appServiceInstalled() }
func (a *TestApp) UpdateTray() error                         { return appUpdateTray() }
func (a *TestApp) TrayRevision() int                         { return a.state.trayRevision }
func (a *TestApp) DNSStatus() (string, error)                { return appServiceEndpointStatus("/dns/status") }
func (a *TestApp) SingboxStatus() (string, error)            { return appServiceEndpointStatus("/singbox/status") }
func (a *TestApp) SetTestService(installed, running, dns bool) {
	a.state.testServiceInstalled = installed
	a.state.testServiceRunning = running
	a.state.testDNSRunning = dns
}

func (a *TestApp) WriteGeneratedConfig() error   { return writeGeneratedConfig(a.state) }
func (a *TestApp) MigrateConfigMode()            { migrateConfigMode(a.state) }
func (a *TestApp) SetRunning(running bool) error { return appSetRunning(running) }
func (a *TestApp) KernelRunning() bool           { return kernelRunning(a.state) }
func (a *TestApp) ReadRuntimeLogs(max int) []map[string]any {
	return readRuntimeLogs(a.state.logPath, max)
}
func (a *TestApp) RunScheduledUpdates(now time.Time) bool { return runScheduledUpdates(a.state, now) }

// PruneLogArchives exposes the daily log archive cleanup to external tests.
func PruneLogArchives(dir string, now time.Time)                    { pruneLogArchives(dir, now) }
func (a *TestApp) RuleProviderContent(id string) (string, error)    { return appRuleProviderContent(id) }
func (a *TestApp) ProfileNodes(id string) ([]map[string]any, error) { return appProfileNodes(id) }
func (a *TestApp) ExportConfig(target string) error {
	_, err := appExportConfig(target)
	return err
}
func (a *TestApp) ImportConfig(source string) error {
	_, err := appImportConfig(source)
	return err
}
func (a *TestApp) SaveSettings(raw string) error          { return appSaveSettings(raw) }
func (a *TestApp) TakeAutoStart() (bool, error)           { return appTakeAutoStart() }
func (a *TestApp) DownloadAllProviders() (string, error)  { return appDownloadAllRuleProviders() }
func (a *TestApp) WriteConfig(raw string) (string, error) { return appWriteConfig(raw) }
func (a *TestApp) ConfigRules() (string, error)           { return appConfigRules() }
func (a *TestApp) AvailableOutbounds() (string, error)    { return appAvailableOutbounds() }
func (a *TestApp) LogFiles() (string, error)              { return appLogFiles() }
func (a *TestApp) WriteAppLog(level, module, message string) error {
	return appWriteAppLog(level, module, message)
}
func (a *TestApp) WriteAppLogs(raw string) error   { return appWriteAppLogs(raw) }
func (a *TestApp) ClearAppLogs() error             { return appClearAppLogs() }
func (a *TestApp) SyncDNS() error                  { return appSyncDNS() }
func (a *TestApp) DataDir() (string, error)        { return appDataDir() }
func (a *TestApp) ActiveConfig() (string, error)   { return appActiveConfig() }
func (a *TestApp) PresetRulesets() (string, error) { return appPresetRulesets() }
func (a *TestApp) SetPresetRulesetDir(dir string)  { presetRulesetDir = dir }
func (a *TestApp) TemplatePolicies(name string) (string, error) {
	return appTemplatePolicies(name)
}
func (a *TestApp) KernelLogLineCount() (string, error) { return appKernelLogLineCount() }
func (a *TestApp) ReadKernelLog(options string) (string, error) {
	return appReadKernelLog(options)
}
func (a *TestApp) ClearKernelLog() (string, error)  { return appClearKernelLog() }
func (a *TestApp) LauncherAvailable() (bool, error) { return appLauncherAvailable() }
func (a *TestApp) LauncherInstalled() (bool, error) { return appLauncherInstalled() }
func (a *TestApp) LauncherAction(action string) (string, error) {
	return appLauncherAction(action)
}
func (a *TestApp) SetLogLineSnapshot(count int)           { a.state.logLineSnapshot = count }
func (a *TestApp) Profiles() (string, error)              { return collectionJSON("profiles") }
func (a *TestApp) AddProfile(body string) (string, error) { return appAddProfile(body) }
func (a *TestApp) DeleteProfile(id string) error          { return appDeleteCollection("profiles", id) }
func (a *TestApp) GetSetting(key, fallback string) (string, error) {
	return appGetSetting(key, fallback)
}
func (a *TestApp) AllSettings() (string, error)          { return appAllSettings() }
func (a *TestApp) UpdateProfile(id, body string) error   { return appUpdateProfileRecord(id, body) }
func (a *TestApp) Policies() (string, error)             { return collectionJSON("policies") }
func (a *TestApp) AddPolicy(body string) (string, error) { return appAddPolicyRecord(body) }
func (a *TestApp) UpdatePolicy(id, body string) error    { return appUpdatePolicyRecord(id, body) }
func (a *TestApp) DeletePolicy(id string) error {
	return removePolicies("[" + strconv.Quote(id) + "]")
}
func (a *TestApp) AddPolicies(body string, clear bool) (int, error) {
	return appAddPolicies(body, clear)
}
func (a *TestApp) DNSServers() (string, error) { return collectionJSON("dnsServers") }
func (a *TestApp) AddDNSServer(body string) (string, error) {
	return appAddRecord("dnsServers", body)
}
func (a *TestApp) ToggleDNSServer(id string, enabled bool) (bool, error) {
	return appToggleDNSServer(id, enabled)
}
func (a *TestApp) SystemProxyStatus() (bool, error) { return appSystemProxyStatus() }
func (a *TestApp) SetSystemProxy(enable bool) error { return appSystemProxy(enable) }
func (a *TestApp) FetchIPDirect() (string, error)   { return appFetchIPDirect() }
func (a *TestApp) ConfigEvents() (string, error)    { return appConfigEvents() }
func (a *TestApp) RuleProviders() (string, error)   { return collectionJSON("ruleProviders") }
func (a *TestApp) OrderCollection(name, body string) error {
	return appOrderCollection(name, body)
}
func (a *TestApp) Collection(name string) (string, error) { return collectionJSON(name) }
func (a *TestApp) AddRecord(collection, body string) (string, error) {
	return appAddRecord(collection, body)
}
func (a *TestApp) DNSServerRefs(id string) ([]map[string]any, error) { return appDnsServerRefs(id) }
func (a *TestApp) Restart() error                                    { return appRestart() }
func (a *TestApp) IsRunning() (bool, error)                          { return appIsRunning() }
func (a *TestApp) StartTime() (int64, error)                         { return appStartTime() }
func (a *TestApp) SetAutoLaunch(enable bool) error                   { return appSetAutoLaunch(enable) }
func (a *TestApp) AutoLaunch() (bool, error)                         { return appGetAutoLaunch() }
func (a *TestApp) OpenDataDirectory() error                          { return appOpenDataDirectory() }
func (a *TestApp) OpenedPath() string                                { return a.state.openedPath }
func (a *TestApp) BuildInfo() map[string]any                         { return appBuildInfo() }
func (a *TestApp) AppVersion() string                                { return resolvedAppVersion() }
func (a *TestApp) SaveRuleProvider(body string) error                { return appSaveRuleProvider(body) }
func (a *TestApp) TemplateList() (string, error)                     { return templateList() }
func (a *TestApp) RuleSetGroups() (string, error)                    { return appRuleSetGroups() }
func (a *TestApp) ImportPresetProviders(body string) (string, error) {
	return appImportPresetProviders(body)
}
func (a *TestApp) NetworkInterfaces() ([]map[string]any, error) { return appNetworkInterfaces() }
func (a *TestApp) ServiceAction(action string) error            { return appServiceAction(action) }
func (a *TestApp) LogDir() (string, error)                      { return appLogDir() }
func (a *TestApp) SaveProfileContent(id, body string) error     { return appSaveProfileContent(id, body) }
func (a *TestApp) ProfileContent(id string) (string, error)     { return appProfileContent(id) }
func (a *TestApp) UpdateRuleProvider(id, body string) error     { return appUpdateRuleProvider(id, body) }
func (a *TestApp) DeleteRuleProvider(id string) error {
	return appDeleteCollection("ruleProviders", id)
}
func (a *TestApp) PolicyOrder(body string) error { return appPolicyOrder(body) }
func (a *TestApp) UpdateRecord(collection, id, body string) error {
	return appUpdateRecord(collection, id, body)
}
func (a *TestApp) DeleteRecord(collection, id string) error {
	return appDeleteCollection(collection, id)
}
func (a *TestApp) RefreshSubscription(id string) error  { return appRefreshSubscription(id) }
func (a *TestApp) AddSubscription(urlText string) error { return appAddSubscription(urlText) }
func (a *TestApp) ImportLocalProfile(path string) error { return appImportLocalProfile(path) }
func (a *TestApp) OpenExternalURL(target string) error  { return openDesktopTarget(target) }
func (a *TestApp) DownloadRuleProvider(id string) error { return appDownloadRuleProvider(id) }
func (a *TestApp) FetchIPThroughProxy() (string, error) { return appFetchIPThroughProxy() }
func (a *TestApp) SetIPLookupURL(raw string)            { a.state.ipLookupURL = raw }
func (a *TestApp) InstallationStatus() (string, error)  { return appInstallationStatus() }
func (a *TestApp) SetSetting(key, value string) error   { return appSetSetting(key, value) }
func (a *TestApp) SetFinalOutbound(value string) error  { return setFinalOutbound(value) }
func (a *TestApp) SetQuitHook(fn func())                { setQuitHook(fn) }
func (a *TestApp) Quit() error                          { return appQuit() }
func (a *TestApp) DNSRunning() bool                     { return a.state.testDNSRunning }

func FindSingboxBinary() string { return findSingboxBinary() }

func FetchAPI(base, secret, endpoint string) ([]map[string]any, error) {
	return fetchAPI(base, secret, endpoint)
}

func CheckServiceOwner(status map[string]any, key, expected string, directory bool) (bool, error) {
	return checkServiceOwner(status, key, expected, directory)
}

func ServiceErrorDetail(result map[string]any) string { return serviceErrorDetail(result) }

func StringValue(v any) string                            { return stringValue(v) }
func MapValue(v any) map[string]any                       { return mapValue(v) }
func SliceValue(v any) []any                              { return sliceValue(v) }
func StringSlice(v any) []string                          { return stringSlice(v) }
func ClashRuleSetToSingbox(content string) map[string]any { return clashRuleSetToSingbox(content) }

func DecodeConfigContent(content string) (map[string]any, error) {
	return decodeConfigContent(content)
}

func ParseKernelGroups(text string) error {
	_, err := parseKernelGroups(text)
	return err
}
