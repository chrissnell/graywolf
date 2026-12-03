package sync

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/chrissnell/graywolf/pkg/configstore"
	"github.com/chrissnell/graywolf/pkg/stationcache"
)

const dedupTimeWindow = 120 * time.Second

func ackRank(state string) int {
	switch state {
	case "rejected":
		return 3
	case "acked":
		return 2
	case "broadcast":
		return 1
	default:
		return 0
	}
}

func mergeMessages(ctx context.Context, store *configstore.Store, msgs []configstore.Message) (int, error) {
	if len(msgs) == 0 {
		return 0, nil
	}
	db := store.DB().WithContext(ctx)
	changed := 0
	for i := range msgs {
		in := msgs[i]
		if in.ThreadKind == "" {
			in.ThreadKind = "dm"
		}
		if in.Kind == "" {
			in.Kind = "text"
		}
		if in.AckState == "" {
			in.AckState = "none"
		}

		winStart := in.CreatedAt.Add(-dedupTimeWindow)
		winEnd := in.CreatedAt.Add(dedupTimeWindow)

		var existing configstore.Message
		err := db.Where(
			`thread_kind = ? AND thread_key = ? AND direction = ? AND from_call = ? AND to_call = ? AND msg_id = ? AND text = ? AND created_at BETWEEN ? AND ?`,
			in.ThreadKind, in.ThreadKey, in.Direction, in.FromCall, in.ToCall, in.MsgID, in.Text, winStart, winEnd,
		).Order("id ASC").First(&existing).Error
		if err == nil {
			updates := map[string]any{}
			if ackRank(in.AckState) > ackRank(existing.AckState) {
				updates["ack_state"] = in.AckState
				if in.AckedAt != nil {
					updates["acked_at"] = in.AckedAt
				}
			}
			if existing.Unread && !in.Unread && !in.UpdatedAt.Before(existing.UpdatedAt) {
				updates["unread"] = false
			}
			if existing.ReceivedByCall == "" && in.ReceivedByCall != "" {
				updates["received_by_call"] = in.ReceivedByCall
			}
			if len(updates) > 0 {
				if !in.UpdatedAt.IsZero() && in.UpdatedAt.After(existing.UpdatedAt) {
					updates["updated_at"] = in.UpdatedAt
				}
				if err := db.Model(&configstore.Message{}).Where("id = ?", existing.ID).Updates(updates).Error; err != nil {
					return changed, err
				}
				changed++
			}
			continue
		}
		if err != gorm.ErrRecordNotFound {
			return changed, err
		}

		row := in
		row.ID = 0
		row.DeletedAt = gorm.DeletedAt{}
		// Never enqueue another device's un-ACKed outbound message for local RF retry.
		row.NextRetryAt = nil
		row.Attempts = 0
		if err := db.Create(&row).Error; err != nil {
			return changed, err
		}
		changed++
	}
	return changed, nil
}

func mergeRxHistory(cache *stationcache.PersistentCache, stations []SyncedStation) int {
	if cache == nil || len(stations) == 0 {
		return 0
	}
	cutoff := time.Now().UTC().Add(-24 * time.Hour)
	var entries []stationcache.CacheEntry
	mergedStations := 0
	for _, st := range stations {
		// Reconstruct oldest-to-newest so trails build chronologically.
		var fresh []SyncedPosition
		for _, p := range st.Positions {
			if p.Timestamp.After(cutoff) {
				fresh = append(fresh, p)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		sort.Slice(fresh, func(i, j int) bool { return fresh[i].Timestamp.Before(fresh[j].Timestamp) })
		for idx, p := range fresh {
			ce := stationcache.CacheEntry{
				Key:        st.Key,
				IsObject:   st.IsObject,
				Callsign:   st.Callsign,
				Source:     st.Source,
				Lat:        p.Lat,
				Lon:        p.Lon,
				HasPos:     true,
				Alt:        p.Alt,
				HasAlt:     p.HasAlt,
				Speed:      p.Speed,
				Course:     p.Course,
				HasCourse:  p.HasCourse,
				Symbol:     st.Symbol,
				Via:        p.Via,
				Path:       append([]string(nil), p.Path...),
				Hops:       p.Hops,
				Direction:  p.Direction,
				Gated:      p.Gated,
				Channel:   p.Channel,
				Comment:   p.Comment,
				Timestamp: p.Timestamp,
			}
			if idx == len(fresh)-1 && st.Weather != nil {
				ce.Weather = st.Weather
			}
			entries = append(entries, ce)
		}
		mergedStations++
	}
	if len(entries) > 0 {
		cache.MergeRemote(entries)
	}
	return mergedStations
}

func collectPortableSettings(ctx context.Context, store *configstore.Store) (*SettingsPayload, string, error) {
	tacs, err := store.ListTacticalCallsigns(ctx)
	if err != nil {
		return nil, "", err
	}
	blocks, err := store.ListBlockedCallsigns(ctx)
	if err != nil {
		return nil, "", err
	}
	var convPrefs []configstore.ConversationPrefs
	if err := store.DB().WithContext(ctx).Order("thread_kind, thread_key").Find(&convPrefs).Error; err != nil {
		return nil, "", err
	}
	units, err := store.GetUnitsConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	theme, err := store.GetThemeConfig(ctx)
	if err != nil {
		return nil, "", err
	}
	msgPrefs, err := store.GetMessagePreferences(ctx)
	if err != nil {
		return nil, "", err
	}

	// Zero auto-increment IDs for canonical hashing across devices.
	for i := range tacs {
		tacs[i].ID = 0
		tacs[i].Callsign = strings.ToUpper(strings.TrimSpace(tacs[i].Callsign))
	}
	sort.Slice(tacs, func(i, j int) bool { return tacs[i].Callsign < tacs[j].Callsign })

	for i := range blocks {
		blocks[i].ID = 0
		blocks[i].Callsign = strings.ToUpper(strings.TrimSpace(blocks[i].Callsign))
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].Callsign < blocks[j].Callsign })

	for i := range convPrefs {
		convPrefs[i].ID = 0
	}
	unitsCopy := configstore.UnitsConfig{System: units.System}
	themeCopy := configstore.ThemeConfig{ThemeID: theme.ThemeID}

	snap := &SettingsPayload{
		Schema:             1,
		TacticalCallsigns:  tacs,
		BlockedCallsigns:   blocks,
		ConversationPrefs:  convPrefs,
		Units:              &unitsCopy,
		Theme:              &themeCopy,
		MessagePreferences: msgPrefs,
	}
	hash, err := hashSettingsPayload(snap)
	if err != nil {
		return nil, "", err
	}
	return snap, hash, nil
}

func hashSettingsPayload(snap *SettingsPayload) (string, error) {
	cp := *snap
	cp.UpdatedAt = time.Time{}
	b, err := json.Marshal(cp)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

func mergeSettings(ctx context.Context, store *configstore.Store, snap *SettingsPayload, localUpdatedAt *time.Time) (bool, string, error) {
	if snap == nil {
		return false, "", nil
	}
	if localUpdatedAt != nil && !snap.UpdatedAt.After(*localUpdatedAt) {
		return false, "", nil
	}

	db := store.DB().WithContext(ctx)

	// Reconcile TacticalCallsigns
	wantTac := map[string]configstore.TacticalCallsign{}
	for _, tc := range snap.TacticalCallsigns {
		cs := strings.ToUpper(strings.TrimSpace(tc.Callsign))
		if cs == "" {
			continue
		}
		tc.ID = 0
		tc.Callsign = cs
		wantTac[cs] = tc
	}
	curTacs, err := store.ListTacticalCallsigns(ctx)
	if err != nil {
		return false, "", err
	}
	haveTac := map[string]configstore.TacticalCallsign{}
	for _, tc := range curTacs {
		cs := strings.ToUpper(strings.TrimSpace(tc.Callsign))
		if _, ok := wantTac[cs]; !ok {
			if err := store.DeleteTacticalCallsign(ctx, tc.ID); err != nil {
				return false, "", err
			}
		} else {
			haveTac[cs] = tc
		}
	}
	for cs, want := range wantTac {
		if ex, ok := haveTac[cs]; !ok {
			if err := store.CreateTacticalCallsign(ctx, &want); err != nil {
				return false, "", err
			}
		} else if ex.Alias != want.Alias || ex.Enabled != want.Enabled {
			if err := db.Model(&configstore.TacticalCallsign{}).Where("id = ?", ex.ID).UpdateColumns(map[string]any{
				"alias":   want.Alias,
				"enabled": want.Enabled,
			}).Error; err != nil {
				return false, "", err
			}
		}
	}

	// Reconcile BlockedCallsigns
	wantBlk := map[string]configstore.BlockedCallsign{}
	for _, b := range snap.BlockedCallsigns {
		cs := strings.ToUpper(strings.TrimSpace(b.Callsign))
		if cs == "" {
			continue
		}
		b.ID = 0
		b.Callsign = cs
		wantBlk[cs] = b
	}
	curBlks, err := store.ListBlockedCallsigns(ctx)
	if err != nil {
		return false, "", err
	}
	haveBlk := map[string]configstore.BlockedCallsign{}
	for _, b := range curBlks {
		cs := strings.ToUpper(strings.TrimSpace(b.Callsign))
		if _, ok := wantBlk[cs]; !ok {
			if err := store.DeleteBlockedCallsign(ctx, b.ID); err != nil {
				return false, "", err
			}
		} else {
			haveBlk[cs] = b
		}
	}
	for cs, want := range wantBlk {
		if ex, ok := haveBlk[cs]; !ok {
			if err := store.CreateBlockedCallsign(ctx, &want); err != nil {
				return false, "", err
			}
		} else if ex.Note != want.Note || ex.Enabled != want.Enabled {
			want.ID = ex.ID
			if err := store.UpdateBlockedCallsign(ctx, &want); err != nil {
				return false, "", err
			}
		}
	}

	// Upsert ConversationPrefs
	for _, cp := range snap.ConversationPrefs {
		cp.ID = 0
		if err := store.UpsertConversationPrefs(ctx, &cp); err != nil {
			return false, "", err
		}
	}

	// Units / Theme / MessagePreferences (best-effort validate & upsert)
	if snap.Units != nil {
		u := *snap.Units
		u.ID = 0
		_ = store.UpsertUnitsConfig(ctx, u)
	}
	if snap.Theme != nil {
		th := *snap.Theme
		th.ID = 0
		_ = store.UpsertThemeConfig(ctx, th)
	}
	if snap.MessagePreferences != nil {
		mp := *snap.MessagePreferences
		mp.ID = 1
		if err := store.UpsertMessagePreferences(ctx, &mp); err != nil {
			return false, "", err
		}
	}

	_, newHash, err := collectPortableSettings(ctx, store)
	if err != nil {
		return true, "", err
	}
	return true, newHash, nil
}
