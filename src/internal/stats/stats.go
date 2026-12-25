// Package stats persists the traffic statistics Rover collects from the
// kernel's Clash-compatible API.
//
// 数据落在一个本地 SQLite 库里（<统计目录>/stats.db），分三层：
//
//   - 原始明细（保留最近 DetailRetention，7 天）：connections 表按连接保存
//     内核给的原样 JSON 与几个原始字段（进程路径、域名、出站链路等），
//     traffic 表保存每条连接每分钟的流量增量。归因（应用名、域名、分组、
//     节点）在查询与日汇总时从原始字段现算，不预先固化，以后改了归因
//     口径可以直接用最近 7 天的原始明细重算。
//   - 日汇总（长期保留，不设过期）：整日都超出明细窗口后，把当天的原始
//     明细按当前口径汇总进 day_totals / day_rankings，再删掉原始明细与
//     不再被引用的连接记录。每天只留总量与几张排名的合计，体量很小，所
//     以一直留着，界面能翻到最早一天。
//   - 记账状态：ledger 与 meta 保存连接账本与重启计数，重启后接着记账。
//
// 项目还在开发阶段，库结构直接按当前版本建表（CREATE TABLE IF NOT
// EXISTS），不做旧版本兼容升级；结构变了就清理本地 stats.db 重建。
//
// 账本记录每条连接的累计上传/下载。内核的计数器从 0 起算，所以第一次见到
// 一条连接时，它的当前值就是这条连接诞生以来的全部流量，直接计入即可；之
// 后只记增量。计数器回退说明内核重启并复用了同一 ID，按新连接重新起算。
package stats

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	// DetailRetention 是原始明细的保留窗口。更早的数据会先汇总成日统计，
	// 再删掉明细，所以库里实际留着的明细最多比这个窗口多出一天（边界日要
	// 等整天都超出窗口才汇总）。
	DetailRetention = 7 * 24 * time.Hour
	// seriesPoints 是曲线序列的目标点数，超出就按步长合并分钟桶。
	seriesPoints = 60
	appLimit     = 10
	domainLimit  = 20
	// groupLimit / nodeLimit 是排名里返回的条数：分组少，节点多。
	groupLimit = 10
	nodeLimit  = 20
	// ledgerMissLimit 是连接连续多少次快照没出现就淘汰。内核偶尔会漏掉
	// 某条连接，立刻淘汰会让它下次出现时被当成新连接重复计入；按缺席
	// 次数算也不受时钟影响。
	ledgerMissLimit = 10
	// ledgerRetireTTL 是淘汰后的连接在「待定表」里保留的时长。连接重新
	// 出现后仍按累计差值续记，不会把累计值整段再记一遍。
	ledgerRetireTTL = 10 * time.Minute
	// dbName 是统计库文件名。
	dbName = "stats.db"
)

// Pair 是一组上传/下载字节数。
type Pair struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Point 是曲线上的一个采样点。
type Point struct {
	Time int64 `json:"time"`
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// Ranked 是排名里的一项，按总流量倒序。
type Ranked struct {
	Name  string `json:"name"`
	Up    int64  `json:"up"`
	Down  int64  `json:"down"`
	Total int64  `json:"total"`
}

// View 是统计页读取的聚合视图。Groups 是节点分组的流量排名，Nodes 是具体
// 节点的流量排名。
type View struct {
	Range    string   `json:"range"`
	Series   []Point  `json:"series"`
	Apps     []Ranked `json:"apps"`
	Domains  []Ranked `json:"domains"`
	Groups   []Ranked `json:"groups"`
	Nodes    []Ranked `json:"nodes"`
	Totals   Pair     `json:"totals"`
	Since    int64    `json:"since"`
	Buckets  int      `json:"buckets"`
	Restarts int      `json:"restarts"`
}

// ledgerEntry 是一条连接已计入的累计字节，以及它连续多少次没出现在快照里。
// raw 缓存这条连接上次落盘的原始字段，用来判断内核后来补上的信息（比如
// 嗅探出来的域名）有没有变化，有变化才重写 connections 行。
type ledgerEntry struct {
	Up     int64
	Down   int64
	Misses int
	raw    rawConn
	hasRaw bool
}

// trafficDelta 是往 traffic 表写的一行增量。
type trafficDelta struct {
	minute int64
	connID string
	up     int64
	down   int64
}

// connDelta 是往 connections 表写的一条连接。首次见到时带上原始 JSON 与
// 原始字段；已经存在的连接只更新 last_seen，其余字段保持首次见到的样子。
type connDelta struct {
	id        string
	firstSeen int64
	lastSeen  int64
	raw       string
	appPath   string
	process   string
	host      string
	sniffHost string
	destIP    string
	dest      string
	chains    string
}

// retiredEntry 是一条刚刚被淘汰的连接的旧账本，带淘汰时间。这类连接若在
// ledgerRetireTTL 内重新出现（内核快照短暂漏掉），还按差值续记，不当成
// 新连接把累计值从头再记一遍。
type retiredEntry struct {
	entry ledgerEntry
	at    time.Time
}

// Store 是统计数据的持久化存储。所有方法自带锁，可以被采集协程与界面线程
// 同时调用。
type Store struct {
	mu      sync.Mutex
	dir     string
	now     func() time.Time
	db      *sql.DB
	ledger  map[string]ledgerEntry
	retired map[string]retiredEntry
	minute  int64
	epoch   int
}

// schema 是统计库的建表脚本。项目还在开发阶段，不保留旧结构迁移；
// 表结构变化时直接删掉本地 stats.db 让应用重新建库即可。
const schema = `
CREATE TABLE IF NOT EXISTS connections (
	conn_id TEXT PRIMARY KEY,
	first_seen INTEGER NOT NULL,
	last_seen INTEGER NOT NULL,
	raw TEXT NOT NULL,
	app_path TEXT NOT NULL DEFAULT '',
	process TEXT NOT NULL DEFAULT '',
	host TEXT NOT NULL DEFAULT '',
	sniff_host TEXT NOT NULL DEFAULT '',
	destination_ip TEXT NOT NULL DEFAULT '',
	destination TEXT NOT NULL DEFAULT '',
	chains TEXT NOT NULL DEFAULT '[]'
);
CREATE TABLE IF NOT EXISTS traffic (
	minute INTEGER NOT NULL,
	conn_id TEXT NOT NULL,
	up INTEGER NOT NULL,
	down INTEGER NOT NULL,
	PRIMARY KEY (minute, conn_id)
);
CREATE INDEX IF NOT EXISTS idx_traffic_conn ON traffic(conn_id);
CREATE TABLE IF NOT EXISTS day_totals (
	day TEXT PRIMARY KEY,
	day_start INTEGER NOT NULL,
	day_end INTEGER NOT NULL,
	up INTEGER NOT NULL,
	down INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS day_rankings (
	day TEXT NOT NULL,
	kind TEXT NOT NULL,
	name TEXT NOT NULL,
	up INTEGER NOT NULL,
	down INTEGER NOT NULL,
	PRIMARY KEY (day, kind, name)
);
CREATE TABLE IF NOT EXISTS ledger (
	id TEXT PRIMARY KEY,
	up INTEGER NOT NULL,
	down INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS meta (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// Open 打开（或新建）统计库目录 dir 下的 SQLite 库，必要时按版本升级表
// 结构，并读回连接账本与重启计数。
func Open(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, fmt.Errorf("统计库目录不能为空")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建统计库目录失败：%w", err)
	}
	s := newStore(dir)
	if err := s.openDB(filepath.Join(dir, dbName)); err != nil {
		return nil, err
	}
	if err := s.load(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

// NewMemory 建一个不落盘的统计库。统计库目录不可用时退回内存模式，
// 统计功能照常可用，只是关掉应用后历史不保留。
func NewMemory() *Store {
	s := newStore("")
	// 内存库走同一套 SQL 查询；驱动都起不来时留个空壳，查询返回空视图。
	_ = s.openDB(":memory:")
	return s
}

func newStore(dir string) *Store {
	return &Store{
		dir:     dir,
		now:     time.Now,
		ledger:  map[string]ledgerEntry{},
		retired: map[string]retiredEntry{},
	}
}

// openDB 打开 SQLite 库并确保表结构存在。连接池固定为一条：库由
// Store 的锁串行访问，单连接既能避开 SQLite 的写锁竞争，也让内存库只有
// 一个实例。
func (s *Store) openDB(dsn string) error {
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return fmt.Errorf("打开统计库失败：%w", err)
	}
	db.SetMaxOpenConns(1)
	// 内存库不支持 WAL，会返回 memory，不算错误。
	for _, pragma := range []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
	} {
		_, _ = db.Exec(pragma)
	}
	if err := ensureSchema(db); err != nil {
		_ = db.Close()
		return err
	}
	s.db = db
	return nil
}

// ensureSchema 按当前结构建表，库已存在时什么也不改。
func ensureSchema(db *sql.DB) error {
	if _, err := db.Exec(schema); err != nil {
		return fmt.Errorf("初始化统计库失败：%w", err)
	}
	return nil
}

// meta 里用到的键。
const (
	metaEpoch = "epoch"
)

// load 读回连接账本与重启计数。原始明细留在库里按需查询，不用搬进内存。
func (s *Store) load() error {
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Query(`SELECT id, up, down FROM ledger`)
	if err != nil {
		return fmt.Errorf("读取连接账本失败：%w", err)
	}
	for rows.Next() {
		var id string
		var up, down int64
		if err := rows.Scan(&id, &up, &down); err != nil {
			rows.Close()
			return fmt.Errorf("读取连接账本失败：%w", err)
		}
		s.ledger[id] = ledgerEntry{Up: up, Down: down}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return fmt.Errorf("读取连接账本失败：%w", err)
	}
	rows.Close()

	var epoch string
	err = s.db.QueryRow(`SELECT value FROM meta WHERE key = ?`, metaEpoch).Scan(&epoch)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("读取统计库状态失败：%w", err)
	}
	s.epoch, _ = strconv.Atoi(epoch)
	return nil
}

// RangeMinutes 返回时间范围键对应的分钟数。all 对应 0，表示全部。
func RangeMinutes() map[string]int64 {
	out := make(map[string]int64, len(rangeMinutes))
	for key, value := range rangeMinutes {
		out[key] = value
	}
	return out
}

// dayLayout 是日期键的格式：年-月-日。
const dayLayout = "2006-01-02"

// unboundedEnd 表示右端不设限。
const unboundedEnd = int64(math.MaxInt64)

// Range 是一次查询覆盖的时间跨度。Start 与 End 都是毫秒时间戳（UTC），
// 两端都含：相对范围以当前时刻为右端，绝对日期区间以本地时区的当天零点
// 为左端、当天最后一毫秒为右端。
type Range struct {
	Key   string
	Start int64
	End   int64
}

// ParseRange 解析范围键：
//
//	10m / 1h / 6h / 24h            相对当前时刻的快捷范围
//	all                             库里有的全部
//	days:2026-12-20:2026-12-22     绝对日期区间，含首尾两天，按本地时区
//
// 无法识别的关键字回退到 1h。
func ParseRange(key string, now time.Time) Range {
	if minutes, ok := rangeMinutes[key]; ok {
		if minutes <= 0 {
			return Range{Key: key, Start: 0, End: unboundedEnd}
		}
		start := now.Truncate(time.Minute).UnixMilli() - minutes*time.Minute.Milliseconds() + time.Minute.Milliseconds()
		return Range{Key: key, Start: start, End: now.UnixMilli()}
	}
	if from, to, ok := parseDayRange(key, now.Location()); ok {
		return Range{Key: key, Start: from, End: to}
	}
	return ParseRange("1h", now)
}

// NormalizeRange 校验范围键，非法时回退到 1h。界面用它判断该高亮哪一档。
func NormalizeRange(key string) string {
	if _, ok := rangeMinutes[key]; ok {
		return key
	}
	if _, _, ok := parseDayRange(key, time.Local); ok {
		return key
	}
	return "1h"
}

// parseDayRange 解析 days:YYYY-MM-DD:YYYY-MM-DD，返回区间两端的毫秒时间戳。
func parseDayRange(key string, loc *time.Location) (int64, int64, bool) {
	parts := strings.Split(key, ":")
	if len(parts) != 3 || parts[0] != "days" {
		return 0, 0, false
	}
	from, err := time.ParseInLocation(dayLayout, parts[1], loc)
	if err != nil {
		return 0, 0, false
	}
	to, err := time.ParseInLocation(dayLayout, parts[2], loc)
	if err != nil {
		return 0, 0, false
	}
	if to.Before(from) {
		from, to = to, from
	}
	// 右端取当天的最后一毫秒，整段都算进来。用下一天的零点减一毫秒，
	// 夏令时切换的日子也不会算错。
	end := time.Date(to.Year(), to.Month(), to.Day()+1, 0, 0, 0, 0, loc).Add(-time.Millisecond)
	return from.UnixMilli(), end.UnixMilli(), true
}

// Dir 返回统计库所在目录。
func (s *Store) Dir() string { return s.dir }

// Ingest 收下一份内核的 /connections 快照，把期间的流量记进当前分钟。
//
// payload 里有两块数据：connections 是每条连接的明细（upload/download 是
// 该连接从 0 起算的累计字节），uploadTotal/downloadTotal 是内核自己的累计
// 流量计数器。
//
// 第一次见到某条连接时它已经从 0 累计了一段，这段流量此前没人记过，直接
// 计入；已知的连接只记增量；计数器回退说明内核重启并复用了同一 ID，按新
// 连接重新起算，这样重启期间的流量不会丢。每条连接首次见到时的原始对象与
// 原始字段一起存进 connections 表，之后只记每条连接每分钟的流量增量，归因
// 口径留给查询与日汇总现算。
//
// 只记录能从连接明细看到并归因的流量；快照之间就结束、从未出现在任何
// 快照里的短连接不计入统计。
func (s *Store) Ingest(payload map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	nowUTC := now.UTC()
	seenAt := now.UnixMilli()
	minute := nowUTC.Truncate(time.Minute).UnixMilli()
	// 先滚动分钟，整理过期数据，再记新快照。
	s.rolloverLocked(minute)
	// 记下提交前的内存状态：写库失败时回滚，内存账本不会跑到库前面。
	prev := ingestSnapshot{
		epoch:   s.epoch,
		ledger:  map[string]ledgerPrev{},
		retired: map[string]retiredPrev{},
	}
	rememberLedger := func(id string) {
		if _, ok := prev.ledger[id]; ok {
			return
		}
		entry, had := s.ledger[id]
		prev.ledger[id] = ledgerPrev{entry: entry, had: had}
	}
	rememberRetired := func(id string) {
		if _, ok := prev.retired[id]; ok {
			return
		}
		retired, had := s.retired[id]
		prev.retired[id] = retiredPrev{entry: retired, had: had}
	}
	rows := make([]trafficDelta, 0)
	connUpserts := make([]connDelta, 0)
	connSeen := make([]connDelta, 0)
	items := connectionItems(payload)
	seen := make(map[string]bool, len(items))
	// touched 是这一拍里账本有变化的连接，落盘时只写它们。
	touched := make([]string, 0, len(items))
	// 一次快照里可能有很多条连接同时回退，但内核只重启了一次。
	rolledBack := false
	for _, item := range items {
		if item == nil {
			continue
		}
		id := stringOf(item["id"])
		if id == "" {
			continue
		}
		seen[id] = true
		up := int64Of(item["upload"])
		down := int64Of(item["download"])
		entry, known := s.ledger[id]
		if !known {
			// 刚被淘汰、又在内核快照里出现的连接：沿用旧账本按差值续记，
			// 不能当成新连接把累计值从头再记一遍。
			if retired, ok := s.retired[id]; ok {
				rememberRetired(id)
				delete(s.retired, id)
				entry = retired.entry
				entry.Misses = 0
				known = true
			}
		}
		var creditUp, creditDown int64
		fresh := false
		switch {
		case !known:
			// 新连接：计数器从 0 起算，当前值就是它诞生以来的全部流量。
			creditUp, creditDown = up, down
			fresh = true
		case up < entry.Up || down < entry.Down:
			// 计数器回退：内核重启后复用了同一 ID，重新起算。
			rolledBack = true
			creditUp, creditDown = up, down
		default:
			creditUp, creditDown = up-entry.Up, down-entry.Down
		}
		if fresh || creditUp > 0 || creditDown > 0 {
			raw := extractConn(item)
			conn := connDelta{id: id, lastSeen: seenAt}
			// 首次见到，或者内核后来补上了信息（比如嗅探出来的域名）才整行
			// 重写；其余时候只刷新 last_seen，不重复写原始 JSON。
			if fresh || !entry.hasRaw || !entry.raw.equal(raw) {
				conn.firstSeen = seenAt
				conn.raw = marshalConn(item)
				conn.appPath, conn.process = raw.appPath, raw.process
				conn.host, conn.sniffHost = raw.host, raw.sniffHost
				conn.destIP, conn.dest = raw.destIP, raw.dest
				conn.chains = encodeChains(raw.chains)
				connUpserts = append(connUpserts, conn)
			} else {
				connSeen = append(connSeen, conn)
			}
			entry.raw = raw
			entry.hasRaw = true
		}
		if creditUp > 0 || creditDown > 0 {
			rows = append(rows, trafficDelta{minute: minute, connID: id, up: creditUp, down: creditDown})
		}
		rememberLedger(id)
		s.ledger[id] = ledgerEntry{Up: up, Down: down, raw: entry.raw, hasRaw: entry.hasRaw}
		touched = append(touched, id)
	}
	if rolledBack {
		s.epoch++
	}
	// 消失的连接保留几拍：内核偶尔会漏掉某条连接，立刻淘汰会让它下次
	// 出现时被当成新连接重复计入。
	evicted := make([]string, 0)
	for id, entry := range s.ledger {
		if seen[id] {
			continue
		}
		entry.Misses++
		if entry.Misses >= ledgerMissLimit {
			rememberLedger(id)
			rememberRetired(id)
			delete(s.ledger, id)
			// 淘汰后进待定表，保留一段时间；期间重新出现仍按差值续记。
			s.retired[id] = retiredEntry{entry: entry, at: now}
			evicted = append(evicted, id)
			continue
		}
		s.ledger[id] = entry
	}
	if err := s.commitLocked(rows, connUpserts, connSeen, touched, evicted); err != nil {
		s.restoreIngestLocked(prev)
		return err
	}
	return nil
}

// ledgerPrev / retiredPrev 是提交前某条连接账本（或待定表条目）的快照，
// 用来在写库失败时把内存状态退回去。
type ledgerPrev struct {
	entry ledgerEntry
	had   bool
}

type retiredPrev struct {
	entry retiredEntry
	had   bool
}

// ingestSnapshot 是一次采集写入前的内存状态，写库失败时整组恢复。
type ingestSnapshot struct {
	epoch   int
	ledger  map[string]ledgerPrev
	retired map[string]retiredPrev
}

func (s *Store) restoreIngestLocked(prev ingestSnapshot) {
	s.epoch = prev.epoch
	for id, p := range prev.ledger {
		if p.had {
			s.ledger[id] = p.entry
		} else {
			delete(s.ledger, id)
		}
	}
	for id, p := range prev.retired {
		if p.had {
			s.retired[id] = p.entry
		} else {
			delete(s.retired, id)
		}
	}
}

// pruneRetiredLocked 删掉待定表里过期太久的连接，内存占用保持有界。
func (s *Store) pruneRetiredLocked(now time.Time) {
	for id, retired := range s.retired {
		if now.Sub(retired.at) >= ledgerRetireTTL {
			delete(s.retired, id)
		}
	}
}

// connectionItems 从快照里取出连接明细。
func connectionItems(payload map[string]any) []map[string]any {
	raw, ok := payload["connections"].([]any)
	if !ok {
		return nil
	}
	items := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if typed, ok := item.(map[string]any); ok {
			items = append(items, typed)
		}
	}
	return items
}

// Tick 推进分钟边界。内核没有流量时也要滚动，否则账本一直停在内存里，
// 超期的明细与日统计也不会被整理。
func (s *Store) Tick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rolloverLocked(s.now().UTC().Truncate(time.Minute).UnixMilli())
}

// rolloverLocked 在分钟推进时整理过期的明细与日统计。
func (s *Store) rolloverLocked(minute int64) {
	if s.minute == 0 {
		s.minute = minute
		return
	}
	if minute <= s.minute {
		return
	}
	s.minute = minute
	now := s.now()
	s.pruneRetiredLocked(now)
	s.maintainLocked(now)
}

// Flush 把账本与重启计数立刻落盘，用于退出前保存。原始明细、账本与重启
// 计数在每次采集时已经写进库里，这里再整体写一遍兜底。
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistStateLocked()
}

// Close 关闭统计库。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return nil
	}
	err := s.db.Close()
	s.db = nil
	return err
}

// commitLocked 把一拍快照的原始明细、账本变化与重启计数落盘，全部在同一个
// 事务里，重启后账本与库里的流量始终对得上。
func (s *Store) commitLocked(rows []trafficDelta, connUpserts, connSeen []connDelta, touched, evicted []string) error {
	if s.db == nil {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if len(connUpserts) > 0 {
		stmt, err := tx.Prepare(`
INSERT INTO connections(conn_id, first_seen, last_seen, raw, app_path, process, host, sniff_host, destination_ip, destination, chains)
VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(conn_id) DO UPDATE SET
	last_seen = excluded.last_seen,
	raw = excluded.raw,
	app_path = excluded.app_path,
	process = excluded.process,
	host = excluded.host,
	sniff_host = excluded.sniff_host,
	destination_ip = excluded.destination_ip,
	destination = excluded.destination,
	chains = excluded.chains`)
		if err != nil {
			return err
		}
		for _, conn := range connUpserts {
			if _, err := stmt.Exec(conn.id, conn.firstSeen, conn.lastSeen, conn.raw,
				conn.appPath, conn.process, conn.host, conn.sniffHost, conn.destIP, conn.dest, conn.chains); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if len(connSeen) > 0 {
		stmt, err := tx.Prepare(`UPDATE connections SET last_seen = ? WHERE conn_id = ?`)
		if err != nil {
			return err
		}
		for _, conn := range connSeen {
			if _, err := stmt.Exec(conn.lastSeen, conn.id); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if len(rows) > 0 {
		stmt, err := tx.Prepare(`
INSERT INTO traffic(minute, conn_id, up, down) VALUES(?, ?, ?, ?)
ON CONFLICT(minute, conn_id) DO UPDATE SET
	up = up + excluded.up,
	down = down + excluded.down`)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if _, err := stmt.Exec(row.minute, row.connID, row.up, row.down); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if len(touched) > 0 {
		stmt, err := tx.Prepare(`
INSERT INTO ledger(id, up, down) VALUES(?, ?, ?)
ON CONFLICT(id) DO UPDATE SET up = excluded.up, down = excluded.down`)
		if err != nil {
			return err
		}
		for _, id := range touched {
			entry := s.ledger[id]
			if _, err := stmt.Exec(id, entry.Up, entry.Down); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if len(evicted) > 0 {
		stmt, err := tx.Prepare(`DELETE FROM ledger WHERE id = ?`)
		if err != nil {
			return err
		}
		for _, id := range evicted {
			if _, err := stmt.Exec(id); err != nil {
				_ = stmt.Close()
				return err
			}
		}
		if err := stmt.Close(); err != nil {
			return err
		}
	}
	if err := writeMetaTx(tx, s); err != nil {
		return err
	}
	return tx.Commit()
}

// writeMetaTx 把重启计数写进 meta 表。
func writeMetaTx(tx *sql.Tx, s *Store) error {
	_, err := tx.Exec(`
INSERT INTO meta(key, value) VALUES(?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, metaEpoch, strconv.Itoa(s.epoch))
	return err
}

// persistStateLocked 把连接账本与重启计数整表写进库里。
func (s *Store) persistStateLocked() error {
	if s.db == nil {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`DELETE FROM ledger`); err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO ledger(id, up, down) VALUES(?, ?, ?)`)
	if err != nil {
		return err
	}
	for id, entry := range s.ledger {
		if _, err := stmt.Exec(id, entry.Up, entry.Down); err != nil {
			_ = stmt.Close()
			return err
		}
	}
	if err := stmt.Close(); err != nil {
		return err
	}
	if err := writeMetaTx(tx, s); err != nil {
		return err
	}
	return tx.Commit()
}

// startOfDay 返回 t 所在时区当天的零点。
func startOfDay(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// nextDay 返回 t 所在时区的下一天零点。用 time.Date 按日历加一天，夏令时
// 切换的日子也是 24 小时整。
func nextDay(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
}

// maintainLocked 整理统计库：把整日都超出明细窗口的日子汇总成日统计并删
// 掉原始明细。日统计长期保留，不做清理。分钟滚动与查询前都会调用。
func (s *Store) maintainLocked(now time.Time) {
	if s.db == nil {
		return
	}
	loc := now.Location()
	detailCutoff := now.Add(-DetailRetention)
	var minMinute sql.NullInt64
	if err := s.db.QueryRow(`SELECT MIN(minute) FROM traffic`).Scan(&minMinute); err == nil && minMinute.Valid {
		day := startOfDay(time.UnixMilli(minMinute.Int64).In(loc), loc)
		for {
			next := nextDay(day, loc)
			// 整日都落在明细窗口之外才汇总，边界日继续保留原始明细。
			if next.After(detailCutoff) {
				break
			}
			if err := s.rollupDayLocked(day, next); err != nil {
				break
			}
			day = next
		}
	}
}

// querier 让汇总查询既能跑在库上也能跑在事务里（日汇总用事务）。
type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

// rollupDayLocked 把一个自然日的原始明细按当前归因口径汇总成日统计，然后
// 删掉这一天的原始明细与不再被引用的连接记录。汇总与删除在同一个事务里，
// 中途失败不会留下半截数据。
func (s *Store) rollupDayLocked(dayStart, dayEnd time.Time) error {
	startMs, endMs := dayStart.UnixMilli(), dayEnd.UnixMilli()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var minutes int
	var up, down int64
	if err := tx.QueryRow(`
SELECT COUNT(DISTINCT minute), COALESCE(SUM(up), 0), COALESCE(SUM(down), 0)
FROM traffic WHERE minute >= ? AND minute < ?`, startMs, endMs).Scan(&minutes, &up, &down); err != nil {
		return err
	}
	if minutes == 0 {
		return nil
	}
	day := dayStart.Format(dayLayout)
	if _, err := tx.Exec(`
INSERT INTO day_totals(day, day_start, day_end, up, down) VALUES(?, ?, ?, ?, ?)
ON CONFLICT(day) DO UPDATE SET
	day_start = excluded.day_start,
	day_end = excluded.day_end,
	up = excluded.up,
	down = excluded.down`, day, startMs, endMs, up, down); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM day_rankings WHERE day = ?`, day); err != nil {
		return err
	}
	// 用查询时的归因口径把当天的原始明细折算成四张排名，以后口径升级只
	// 影响未来汇总，已经汇总的历史保持当时的结论。
	apps, domains, groups, nodes, err := detailRankings(tx, startMs, endMs)
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`INSERT INTO day_rankings(day, kind, name, up, down) VALUES(?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	for _, entry := range []struct {
		kind   string
		values map[string]Pair
	}{
		{"app", apps}, {"domain", domains}, {"group", groups}, {"node", nodes},
	} {
		for name, value := range entry.values {
			if _, err := stmt.Exec(day, entry.kind, name, value.Up, value.Down); err != nil {
				_ = stmt.Close()
				return err
			}
		}
	}
	if err := stmt.Close(); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM traffic WHERE minute >= ? AND minute < ?`, startMs, endMs); err != nil {
		return err
	}
	// 明细删掉后，把不再被任何明细引用、也不在活跃账本里的老连接一并清
	// 掉；还在用或还会续上的连接留着原始记录，之后有增量时不会丢归因。
	if _, err := tx.Exec(`
DELETE FROM connections
WHERE last_seen < ?
  AND conn_id NOT IN (SELECT id FROM ledger)
  AND conn_id NOT IN (SELECT DISTINCT conn_id FROM traffic)`, endMs); err != nil {
		return err
	}
	return tx.Commit()
}

// Total 按时间范围汇总统计库里已有的上传/下载字节数，不计算曲线与排名。
// 首页仪表盘的「今日流量」每份快照只需要一个合计数，不必跑完整 Snapshot。
func (s *Store) Total(rangeKey string) Pair {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.db == nil {
		return Pair{}
	}
	span := ParseRange(rangeKey, s.now())
	end := exclusiveEnd(span.End)
	var total Pair
	if err := s.db.QueryRow(`
SELECT COALESCE(SUM(up), 0), COALESCE(SUM(down), 0)
FROM (
	SELECT SUM(up) AS up, SUM(down) AS down
	FROM traffic WHERE minute >= ? AND minute < ? GROUP BY minute
	UNION ALL
	SELECT up, down FROM day_totals WHERE day_start >= ? AND day_start <= ?
)`, span.Start, end, span.Start, span.End).Scan(&total.Up, &total.Down); err != nil {
		return Pair{}
	}
	return total
}

// Snapshot 按时间范围汇总统计库里已有的数据。
func (s *Store) Snapshot(rangeKey string) View {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked(rangeKey)
}

var rangeMinutes = map[string]int64{
	"10m": 10, "1h": 60, "6h": 360, "24h": 1440, "all": 0,
}

// snapshotLocked 汇总范围内的数据：原始明细按分钟现算、更早的日子按天统
// 计，两段合并成总量、曲线与四张排名。曲线最多 seriesPoints 个点（按步长
// 合并），排名返回按总流量倒序的前若干名。
func (s *Store) snapshotLocked(rangeKey string) View {
	now := s.now()
	span := ParseRange(rangeKey, now)
	view := View{
		Range:    span.Key,
		Series:   []Point{},
		Apps:     []Ranked{},
		Domains:  []Ranked{},
		Groups:   []Ranked{},
		Nodes:    []Ranked{},
		Restarts: s.epoch,
	}
	if s.db == nil {
		return view
	}
	s.maintainLocked(now)
	first, last := s.queryTotalsLocked(span, &view)
	view.Since = first
	view.Series = s.querySeriesLocked(span, first, last, now.Location())
	apps, domains, groups, nodes := s.queryRankingsLocked(span)
	view.Apps = rankingList(apps, appLimit)
	view.Domains = rankingList(domains, domainLimit)
	view.Groups = rankingList(groups, groupLimit)
	view.Nodes = rankingList(nodes, nodeLimit)
	return view
}

// exclusiveEnd 把闭区间右端换成开区间右端，给 minute < ? 的条件用。
func exclusiveEnd(end int64) int64 {
	if end == math.MaxInt64 {
		return end
	}
	return end + 1
}

// queryTotalsLocked 汇总范围内的总量、桶数与起止时间。原始明细按分钟聚合
// 与日统计各算一段再合起来，两段覆盖的时间不重叠。
func (s *Store) queryTotalsLocked(span Range, view *View) (int64, int64) {
	end := exclusiveEnd(span.End)
	row := s.db.QueryRow(`
SELECT COALESCE(SUM(up), 0), COALESCE(SUM(down), 0),
       COUNT(*), COALESCE(MIN(lo), 0), COALESCE(MAX(hi), 0)
FROM (
	SELECT SUM(up) AS up, SUM(down) AS down, minute AS lo, minute AS hi
	FROM traffic WHERE minute >= ? AND minute < ? GROUP BY minute
	UNION ALL
	SELECT up, down, day_start AS lo, day_start AS hi
	FROM day_totals WHERE day_start >= ? AND day_start <= ?
)`, span.Start, end, span.Start, span.End)
	var up, down, first, last int64
	var buckets int
	if err := row.Scan(&up, &down, &buckets, &first, &last); err != nil {
		return 0, 0
	}
	view.Totals = Pair{Up: up, Down: down}
	view.Buckets = buckets
	return first, last
}

// querySeriesLocked 把范围内的数据整理成曲线点。超过 7 天的范围一定按自
// 然日给点（每天一个点，时间取本地零点），最近 7 天的分钟明细按当天求和、
// 更早的日子直接取日统计；7 天以内的范围按分钟桶合并，步长按数据的起点对
// 齐而不是按纪元对齐，合并后的点数严格不超过 seriesPoints，曲线也不会因
// 为对齐而多出一个空点。
func (s *Store) querySeriesLocked(span Range, first, last int64, loc *time.Location) []Point {
	if first <= 0 || last < first {
		return make([]Point, 0, seriesPoints)
	}
	duration := span.End - span.Start
	if span.End == unboundedEnd {
		// 「全部」范围没有显式跨度，按实际数据的起止算。
		duration = last - first
	}
	if duration > DetailRetention.Milliseconds() {
		return s.queryDailySeriesLocked(span, loc)
	}
	points := make([]Point, 0, seriesPoints)
	spanMinutes := (last-first)/time.Minute.Milliseconds() + 1
	step := int64(1)
	if spanMinutes > seriesPoints {
		step = (spanMinutes + seriesPoints - 1) / seriesPoints
	}
	divisor := step * time.Minute.Milliseconds()
	end := exclusiveEnd(span.End)
	rows, err := s.db.Query(`
SELECT slot, COALESCE(SUM(up), 0), COALESCE(SUM(down), 0)
FROM (
	SELECT (minute - ?) / ? AS slot, SUM(up) AS up, SUM(down) AS down
	FROM traffic WHERE minute >= ? AND minute < ? GROUP BY minute
	UNION ALL
	SELECT (day_start - ?) / ? AS slot, up, down
	FROM day_totals WHERE day_start >= ? AND day_start <= ?
)
GROUP BY slot ORDER BY slot`,
		first, divisor, span.Start, end,
		first, divisor, span.Start, span.End)
	if err != nil {
		return points
	}
	defer rows.Close()
	for rows.Next() {
		var slot, up, down int64
		if err := rows.Scan(&slot, &up, &down); err != nil {
			return points
		}
		points = append(points, Point{Time: first + slot*divisor, Up: up, Down: down})
	}
	return points
}

// queryDailySeriesLocked 按自然日汇总曲线：分钟明细按本地日期归并、日统计
// 直接按天取，两边同一天合并成一个点。超过 7 天的范围都走这条路，曲线就是
// 每日数据。
func (s *Store) queryDailySeriesLocked(span Range, loc *time.Location) []Point {
	byDay := map[int64]Pair{}
	end := exclusiveEnd(span.End)
	rows, err := s.db.Query(`
SELECT minute, SUM(up), SUM(down) FROM traffic
WHERE minute >= ? AND minute < ? GROUP BY minute`, span.Start, end)
	if err == nil {
		for rows.Next() {
			var minute, up, down int64
			if err := rows.Scan(&minute, &up, &down); err != nil {
				break
			}
			day := startOfDay(time.UnixMilli(minute).In(loc), loc).UnixMilli()
			value := byDay[day]
			value.Up += up
			value.Down += down
			byDay[day] = value
		}
		rows.Close()
	}
	dayRows, err := s.db.Query(`
SELECT day_start, up, down FROM day_totals
WHERE day_start >= ? AND day_start <= ?`, span.Start, span.End)
	if err == nil {
		for dayRows.Next() {
			var day, up, down int64
			if err := dayRows.Scan(&day, &up, &down); err != nil {
				break
			}
			value := byDay[day]
			value.Up += up
			value.Down += down
			byDay[day] = value
		}
		dayRows.Close()
	}
	days := make([]int64, 0, len(byDay))
	for day := range byDay {
		days = append(days, day)
	}
	sort.Slice(days, func(i, j int) bool { return days[i] < days[j] })
	points := make([]Point, 0, len(days))
	for _, day := range days {
		value := byDay[day]
		points = append(points, Point{Time: day, Up: value.Up, Down: value.Down})
	}
	return points
}

// detailRankings 用原始明细现算四张排名：按原始字段分组求和，再折算成应
// 用名、域名、节点分组与节点。分组在 SQL 里做，折算只处理分组后的少量行。
func detailRankings(q querier, startMs, endExclusiveMs int64) (apps, domains, groups, nodes map[string]Pair, err error) {
	apps = map[string]Pair{}
	domains = map[string]Pair{}
	groups = map[string]Pair{}
	nodes = map[string]Pair{}

	rows, err := q.Query(`
SELECT c.app_path, c.process, COALESCE(SUM(t.up), 0), COALESCE(SUM(t.down), 0)
FROM traffic t JOIN connections c ON c.conn_id = t.conn_id
WHERE t.minute >= ? AND t.minute < ?
GROUP BY c.app_path, c.process`, startMs, endExclusiveMs)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		var appPath, process string
		var up, down int64
		if err := rows.Scan(&appPath, &process, &up, &down); err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		mergePair(apps, appLabel(appPath, process), up, down)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()

	rows, err = q.Query(`
SELECT c.host, c.sniff_host, c.destination_ip, c.destination, COALESCE(SUM(t.up), 0), COALESCE(SUM(t.down), 0)
FROM traffic t JOIN connections c ON c.conn_id = t.conn_id
WHERE t.minute >= ? AND t.minute < ?
GROUP BY c.host, c.sniff_host, c.destination_ip, c.destination`, startMs, endExclusiveMs)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		var host, sniffHost, destIP, dest string
		var up, down int64
		if err := rows.Scan(&host, &sniffHost, &destIP, &dest, &up, &down); err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		mergePair(domains, domainLabel(host, sniffHost, destIP, dest), up, down)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()

	// 分组与节点都来自出站链路，一次分组查询同时折算两张排名。
	rows, err = q.Query(`
SELECT c.chains, COALESCE(SUM(t.up), 0), COALESCE(SUM(t.down), 0)
FROM traffic t JOIN connections c ON c.conn_id = t.conn_id
WHERE t.minute >= ? AND t.minute < ?
GROUP BY c.chains`, startMs, endExclusiveMs)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for rows.Next() {
		var encoded string
		var up, down int64
		if err := rows.Scan(&encoded, &up, &down); err != nil {
			rows.Close()
			return nil, nil, nil, nil, err
		}
		group, node := routeFromChains(decodeChains(encoded))
		if group != "" {
			mergePair(groups, group, up, down)
		}
		if node != "" {
			mergePair(nodes, node, up, down)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, nil, nil, err
	}
	rows.Close()
	return apps, domains, groups, nodes, nil
}

// queryRankingsLocked 把范围内的原始明细与更早日子的日汇总合起来算四张
// 排名，先合并完整集合再排序截断，不会漏掉合计后靠前的条目。
func (s *Store) queryRankingsLocked(span Range) (apps, domains, groups, nodes map[string]Pair) {
	apps = map[string]Pair{}
	domains = map[string]Pair{}
	groups = map[string]Pair{}
	nodes = map[string]Pair{}
	detailApps, detailDomains, detailGroups, detailNodes, err := detailRankings(s.db, span.Start, exclusiveEnd(span.End))
	if err == nil {
		mergeMaps(apps, detailApps)
		mergeMaps(domains, detailDomains)
		mergeMaps(groups, detailGroups)
		mergeMaps(nodes, detailNodes)
	}
	rows, err := s.db.Query(`
SELECT r.kind, r.name, COALESCE(SUM(r.up), 0), COALESCE(SUM(r.down), 0)
FROM day_rankings r JOIN day_totals t ON t.day = r.day
WHERE t.day_start >= ? AND t.day_start <= ?
GROUP BY r.kind, r.name`, span.Start, span.End)
	if err != nil {
		return apps, domains, groups, nodes
	}
	defer rows.Close()
	for rows.Next() {
		var kind, name string
		var up, down int64
		if err := rows.Scan(&kind, &name, &up, &down); err != nil {
			return apps, domains, groups, nodes
		}
		switch kind {
		case "app":
			mergePair(apps, name, up, down)
		case "domain":
			mergePair(domains, name, up, down)
		case "group":
			mergePair(groups, name, up, down)
		case "node":
			mergePair(nodes, name, up, down)
		}
	}
	return apps, domains, groups, nodes
}

func mergePair(target map[string]Pair, name string, up, down int64) {
	if name == "" || (up == 0 && down == 0) {
		return
	}
	value := target[name]
	value.Up += up
	value.Down += down
	target[name] = value
}

func mergeMaps(target, source map[string]Pair) {
	for name, value := range source {
		mergePair(target, name, value.Up, value.Down)
	}
}

// rankingList 把归并好的排名按总流量倒序截断到 limit 条。
func rankingList(values map[string]Pair, limit int) []Ranked {
	out := make([]Ranked, 0, len(values))
	for name, value := range values {
		out = append(out, Ranked{Name: name, Up: value.Up, Down: value.Down, Total: value.Up + value.Down})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Total != out[j].Total {
			return out[i].Total > out[j].Total
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// rawConn 是从内核连接对象里抽出来的原始字段，归因时再折算成展示名。
type rawConn struct {
	appPath   string
	process   string
	host      string
	sniffHost string
	destIP    string
	dest      string
	chains    []string
}

// equal 判断两条原始字段是否完全一致，用来避免重复重写 connections 行。
func (r rawConn) equal(other rawConn) bool {
	if r.appPath != other.appPath || r.process != other.process || r.host != other.host ||
		r.sniffHost != other.sniffHost || r.destIP != other.destIP || r.dest != other.dest {
		return false
	}
	if len(r.chains) != len(other.chains) {
		return false
	}
	for index := range r.chains {
		if r.chains[index] != other.chains[index] {
			return false
		}
	}
	return true
}

// extractConn 从连接对象里取原始字段：进程路径、进程名、各级域名来源与
// 出站链路，都保留内核给的原值，不做任何折算。
func extractConn(item map[string]any) rawConn {
	meta := mapOf(item["metadata"])
	return rawConn{
		appPath:   firstNonEmpty(stringOf(meta["processPath"]), stringOf(item["processPath"])),
		process:   firstNonEmpty(stringOf(meta["process"]), stringOf(item["process"])),
		host:      firstNonEmpty(stringOf(item["host"]), stringOf(meta["host"])),
		sniffHost: stringOf(meta["sniffHost"]),
		destIP:    stringOf(meta["destinationIP"]),
		dest:      stringOf(meta["destination"]),
		chains:    chainOf(item),
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// marshalConn 保留连接对象的原样 JSON，后续升级可以从这里取新增字段。
func marshalConn(item map[string]any) string {
	body, err := json.Marshal(item)
	if err != nil {
		return "{}"
	}
	return string(body)
}

func encodeChains(chains []string) string {
	if len(chains) == 0 {
		return "[]"
	}
	body, err := json.Marshal(chains)
	if err != nil {
		return "[]"
	}
	return string(body)
}

func decodeChains(encoded string) []string {
	if encoded == "" || encoded == "[]" {
		return nil
	}
	var chains []string
	if json.Unmarshal([]byte(encoded), &chains) != nil {
		return nil
	}
	return chains
}

// appLabel 把原始进程路径/进程名折算成应用名：优先进程路径的文件名，其次
// 进程名。
func appLabel(appPath, process string) string {
	raw := firstNonEmpty(appPath, process)
	if raw == "" {
		return "未知应用"
	}
	if index := strings.LastIndexAny(raw, `/\`); index >= 0 {
		raw = raw[index+1:]
	}
	return raw
}

// domainLabel 按 host / sniffHost / 目标 IP / 目标地址依次兜底取域名。
func domainLabel(host, sniffHost, destIP, dest string) string {
	if value := firstNonEmpty(host, sniffHost, destIP, dest); value != "" {
		return value
	}
	return "未知域名"
}

// chainLabels 是内核内部保留的出站 tag 的显示名，跟连接页、策略页同一套
// 叫法，免得同一个东西在两个页面里两个名字。
var chainLabels = map[string]string{
	"selector_out":    "代理",
	"direct_out":      "直连",
	"block_out":       "拦截",
	"final":           "当前选择",
	"chain_front_out": "前置代理链",
	"chain_back_out":  "后置代理链",
}

// routeFromChains 从出站链路里解析出「节点分组」与「具体节点」。
//
// 内核把链路倒着排（chains[0] 是真正出网的叶子出站），后面依次是包住它
// 的分组，由内到外。所以：
//
//   - chains[0] 是具体节点；
//   - chains[1] 是直接选中这个节点的分组，也就是用户配置里看到的节点分组。
//
// 取最内层的分组而不是最外层，是为了让历史数据可比：节点归属哪个分组是
// 订阅配置本身的属性，策略改了指向也不会让过去的排名整体重排。
//
// 直连与拦截不是节点，但它们也是一条真实的出站路径：归到同名分组里，这
// 样「多少流量没走代理」在分组排名里看得见。
func routeFromChains(chains []string) (group string, node string) {
	if len(chains) == 0 {
		return "", ""
	}
	leaf := chains[0]
	if len(chains) == 1 {
		// 规则直接命中一个出站，没有分组这一层。
		if label, ok := chainLabels[leaf]; ok {
			return label, ""
		}
		return "", leaf
	}
	group = chains[1]
	if label, ok := chainLabels[group]; ok {
		group = label
	}
	if _, ok := chainLabels[leaf]; ok {
		// 叶子是内部出站（直连/拦截），没有具体节点。
		return group, ""
	}
	return group, leaf
}

// routeOf 从连接对象里解析出「节点分组」与「具体节点」。
func routeOf(item map[string]any) (group string, node string) {
	return routeFromChains(chainOf(item))
}

// chainOf 取出连接的出站链路。
func chainOf(item map[string]any) []string {
	raw := item["chains"]
	if raw == nil {
		raw = item["chain"]
	}
	switch typed := raw.(type) {
	case []any:
		out := make([]string, 0, len(typed))
		for _, value := range typed {
			if name := stringOf(value); name != "" {
				out = append(out, name)
			}
		}
		return out
	case string:
		if typed == "" {
			return nil
		}
		return []string{typed}
	default:
		return nil
	}
}

func stringOf(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case float64:
		return fmt.Sprintf("%.0f", typed)
	case bool:
		if typed {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func int64Of(value any) int64 {
	switch typed := value.(type) {
	case float64:
		if typed <= 0 {
			return 0
		}
		return int64(typed)
	case int64:
		if typed < 0 {
			return 0
		}
		return typed
	case int:
		if typed < 0 {
			return 0
		}
		return int64(typed)
	default:
		return 0
	}
}

func mapOf(value any) map[string]any {
	if typed, ok := value.(map[string]any); ok {
		return typed
	}
	return nil
}
