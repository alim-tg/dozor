package store

import (
	"database/sql"
	"fmt"

	_ "modernc.org/sqlite"
)

const schema = `
create table if not exists results(
  check_id text not null, loc text not null, source text not null default 'node', ts integer not null,
  ok integer not null, kind text, err text, status integer, total integer, dns integer, conn integer, tls integer,
  ttfb integer, transfer integer, bytes integer, ip text, cert_days integer, assets integer, asset_ms integer, detail text);
create index if not exists results_check_ts on results(check_id, ts);
create index if not exists results_ts on results(ts);

create table if not exists rollup_hour(
  check_id text not null, loc text not null, hour integer not null, n integer, fails integer,
  p50 integer, p95 integer, dns integer, conn integer, tls integer, ttfb integer, transfer integer,
  primary key(check_id, loc, hour));

create table if not exists metrics(
  node text not null, ts integer not null, cpu real, load1 real, mem_total integer, mem_avail integer,
  swap_total integer, swap_free integer, disk_total integer, disk_free integer, net_rx real, net_tx real, uptime real, oom integer);
create index if not exists metrics_node_ts on metrics(node, ts);

create table if not exists metrics_hour(
  node text not null, hour integer not null, cpu real, cpu_max real, load1 real, mem_used real, mem_max real,
  disk_used real, net_rx real, net_tx real, primary key(node, hour));

create table if not exists nodes(name text primary key, last_seen integer, ip text, version text, snapshot text);

create table if not exists incidents(
  id integer primary key autoincrement, key text not null, scope text not null, severity text not null,
  title text not null, detail text, opened integer not null, resolved integer, notified integer,
  msg_id integer, acked integer default 0, muted integer default 0);
create index if not exists incidents_key on incidents(key, resolved);
create index if not exists incidents_opened on incidents(opened);

create table if not exists mutes(pattern text primary key, until integer not null, reason text);
create table if not exists kv(k text primary key, v text);

create table if not exists seo_pages(
  site text not null, url text not null, fetched integer, status integer, in_sitemap integer, data text, issues text,
  primary key(site, url));
create table if not exists seo_events(id integer primary key autoincrement, site text, url text, ts integer, field text, old text, new text);
create index if not exists seo_events_site on seo_events(site, ts);
create table if not exists seo_runs(id integer primary key autoincrement, site text, ts integer, urls integer, ok integer,
  issues integer, score integer, sitemap integer, robots text, data text);
create index if not exists seo_runs_site on seo_runs(site, ts);

create table if not exists rum_hourly(site text, country text, hour integer, sessions integer, views integer, errors integer,
  lcp real, inp real, cls real, ttfb real, vitals integer, primary key(site, country, hour));

create table if not exists domains(name text primary key, expires integer, registrar text, checked integer, err text);
create table if not exists dns_state(name text, type text, source text, answer text, ok integer, checked integer, primary key(name, type, source));

create table if not exists search_stats(source text, site text, day text, metric text, dim text, value real,
  primary key(source, site, day, metric, dim));

create table if not exists sessions(token text primary key, expires integer);
create table if not exists login_tokens(token text primary key, expires integer);
create table if not exists heartbeats(id text primary key, last integer);
`

func Open(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(on)", path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	return db, nil
}
