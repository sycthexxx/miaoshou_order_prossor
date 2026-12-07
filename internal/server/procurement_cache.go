package server

import (
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type procurementCacheKey struct {
	account     string
	shop        string
	gifts       bool
	userID      int64
	authVersion int64
}
type procurementCacheEntry struct {
	mu          sync.Mutex
	data        map[string]any
	evicted     bool
	subscribers map[chan map[string]any]struct{}
}
type procurementCache struct {
	mu         sync.Mutex
	entries    map[procurementCacheKey]*procurementCacheEntry
	revision   int64
	historical map[string]map[int64]int64
	load       func(procurementCacheKey) (map[string]any, error)
}

func (c *procurementCache) lockEntry(key procurementCacheKey) *procurementCacheEntry {
	for {
		c.mu.Lock()
		if c.entries == nil {
			c.entries = make(map[procurementCacheKey]*procurementCacheEntry)
		}
		entry := c.entries[key]
		if entry == nil {
			entry = &procurementCacheEntry{}
			c.entries[key] = entry
		}
		c.mu.Unlock()
		entry.mu.Lock()
		if !entry.evicted {
			return entry
		}
		// An account refresh removed this inactive entry while we waited.
		entry.mu.Unlock()
	}
}

func (c *procurementCache) get(key procurementCacheKey, refresh bool) (map[string]any, error) {
	entry := c.lockEntry(key)
	defer entry.mu.Unlock()
	return c.readLocked(key, entry, refresh)
}

func (c *procurementCache) readLocked(key procurementCacheKey, entry *procurementCacheEntry, refresh bool) (map[string]any, error) {
	if entry.data != nil && !refresh {
		return entry.data, nil
	}
	data, err := c.load(key)
	if err != nil {
		return nil, err
	}
	data["createdAt"] = time.Now().UnixMilli()
	c.replaceLocked(key.account, entry, data)
	return data, nil
}

func (c *procurementCache) setHistorical(account string, units map[int64]int64) {
	c.mu.Lock()
	if c.historical == nil {
		c.historical = make(map[string]map[int64]int64)
	}
	if maps.Equal(c.historical[account], units) {
		c.mu.Unlock()
		return
	}
	c.historical[account] = maps.Clone(units)
	var entries []*procurementCacheEntry
	for key, entry := range c.entries {
		if key.account == account {
			entries = append(entries, entry)
		}
	}
	c.mu.Unlock()
	for _, entry := range entries {
		entry.mu.Lock()
		if entry.data != nil {
			data := maps.Clone(entry.data)
			c.replaceLocked(account, entry, data)
		}
		entry.mu.Unlock()
	}
}

func (c *procurementCache) replaceLocked(account string, entry *procurementCacheEntry, data map[string]any) {
	c.mu.Lock()
	// Reconnecting clients can still hold a revision from an evicted entry.
	c.revision = max(time.Now().UnixMilli(), c.revision+1)
	data["revision"] = c.revision
	data["historicalPurchased"] = c.historical[account]
	c.mu.Unlock()
	entry.data = data
	entry.publishLocked(data)
}

var offerPath = regexp.MustCompile(`^/offer/([0-9]+)\.html$`)
var offerNumber = regexp.MustCompile(`^[0-9]{1,40}$`)

func sourceOfferID(group map[string]any) string {
	raw, _ := group["url"].(string)
	u, err := url.Parse(raw)
	if err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() == "detail.1688.com" {
		if match := offerPath.FindStringSubmatch(u.Path); len(match) == 2 {
			return match[1]
		}
	}
	source, _ := group["source"].(map[string]any)
	id := fmt.Sprint(source["sourceItemId"])
	if source["source"] == "1688" && offerNumber.MatchString(id) {
		return id
	}
	return ""
}
func summaryOfferSnapshot(data map[string]any, account, offer string) (map[string]any, bool) {
	all, _ := data["groups"].([]map[string]any)
	var matching []map[string]any
	for _, group := range all {
		reason, _ := group["reason"].(string)
		if reason == "" && sourceOfferID(group) == offer {
			matching = append(matching, group)
		}
	}
	return buildOfferSnapshot(matching, data["createdAt"], account, offer)
}

func buildOfferSnapshot(groups []map[string]any, createdAt any, account, offer string) (map[string]any, bool) {
	variants := map[string]map[string]any{}
	title := ""
	var sourceStatus any = map[string]any{"state": "unknown", "reason": "", "checkedAt": "", "source": ""}
	for _, g := range groups {
		if status, ok := g["sourceStatus"]; ok {
			sourceStatus = status
		}
		if title == "" {
			title, _ = g["title"].(string)
		}
		rows, _ := g["variants"].([]map[string]any)
		for _, v := range rows {
			n, err := strconv.ParseInt(fmt.Sprint(v["quantity"]), 10, 64)
			if err != nil || n <= 0 || n > 9007199254740991 {
				continue
			}
			spec, _ := v["spec"].(string)
			current := variants[spec]
			if current == nil {
				current = map[string]any{"spec": spec, "quantity": int64(0)}
				variants[spec] = current
			}
			if current["quantity"].(int64) > 9007199254740991-n {
				continue
			}
			current["quantity"] = current["quantity"].(int64) + n
			images, _ := current["images"].([]string)
			incoming, _ := v["images"].([]string)
			for _, image := range incoming {
				u, err := url.Parse(image)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					continue
				}
				found := false
				for _, existing := range images {
					if existing == image {
						found = true
						break
					}
				}
				if !found && len(images) < 6 {
					images = append(images, image)
				}
			}
			if len(images) > 0 {
				current["images"] = images
			}
		}
	}
	if len(variants) == 0 {
		return nil, false
	}
	if strings.TrimSpace(title) == "" {
		title = "待采购商品"
	}
	specs := []string{}
	for spec := range variants {
		specs = append(specs, spec)
	}
	sort.Strings(specs)
	out := []map[string]any{}
	for _, spec := range specs {
		out = append(out, variants[spec])
	}
	// Deliberately construct a narrow DTO: no order lines, buyer fields, supplier
	// assignments, or original product payload crosses into the extension.
	return map[string]any{"version": 1, "offerId": offer, "url": "https://detail.1688.com/offer/" + offer + ".html", "account": account, "title": title, "createdAt": createdAt, "variants": out, "sourceStatus": sourceStatus}, true
}

// Only immutable complete snapshots enter these queues. Slow consumers retain
// the latest version; no network IO runs while cache locks are held.
func (e *procurementCacheEntry) publishLocked(data map[string]any) {
	for ch := range e.subscribers {
		select {
		case ch <- data:
		default:
			select {
			case <-ch:
			default:
			}
			ch <- data
		}
	}
}
func (c *procurementCache) subscribe(key procurementCacheKey) (<-chan map[string]any, func(), error) {
	e := c.lockEntry(key)
	defer e.mu.Unlock()
	data, err := c.readLocked(key, e, false)
	if err != nil {
		return nil, nil, err
	}
	if e.subscribers == nil {
		e.subscribers = map[chan map[string]any]struct{}{}
	}
	ch := make(chan map[string]any, 1)
	e.subscribers[ch] = struct{}{}
	ch <- data
	cancel := func() { e.mu.Lock(); delete(e.subscribers, ch); e.mu.Unlock() }
	return ch, cancel, nil
}
func (c *procurementCache) refreshAccount(account string) error {
	return c.refreshReports(account, map[string]bool{account: true})
}

// Newly changed accounts invalidate every scope. For earlier failures the
// subscribed entry already has nil data, so only that scope needs a retry.
func (c *procurementCache) refreshReports(onlyAccount string, changed map[string]bool) error {
	c.mu.Lock()
	entries := make(map[procurementCacheKey]*procurementCacheEntry)
	for key, entry := range c.entries {
		if onlyAccount == "" || key.account == onlyAccount {
			entries[key] = entry
		}
	}
	c.mu.Unlock()
	var first error
	for key, entry := range entries {
		entry.mu.Lock()
		if changed[key.account] {
			entry.data = nil
		} else if entry.data != nil {
			entry.mu.Unlock()
			continue
		}
		if len(entry.subscribers) == 0 {
			if !entry.evicted {
				c.mu.Lock()
				delete(c.entries, key)
				entry.evicted = true
				c.mu.Unlock()
			}
		} else if _, err := c.readLocked(key, entry, false); err != nil && first == nil {
			first = fmt.Errorf("账户 %s 采购汇总刷新失败：%w", key.account, err)
		}
		entry.mu.Unlock()
	}
	return first
}
