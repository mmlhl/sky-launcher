// @summary 多渠道账号自动建号/绑定/合并/设为主渠道、排序及按 ID 清理
package core

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"sky-launcher/internal/auth"
	"sky-launcher/internal/platform/win"
	"sky-launcher/internal/runtime"
)

// AccountPatch 描述账号部分更新字段（nil 表示保持原值）。
type AccountPatch struct {
	Label         *string   `json:"label,omitempty"`
	Tags          *[]string `json:"tags,omitempty"`
	QualityMode   *string   `json:"quality_mode,omitempty"`
	QualityFps    *int      `json:"quality_fps,omitempty"`
	DisplayMode   *string   `json:"display_mode,omitempty"`
	AutoEnterMode *string   `json:"auto_enter_mode,omitempty"`
}

// AccountMatchesSteamID 判断账号是否绑定或关联了指定的 SteamID64（用于识别与本机当前 Steam 客户端登录的同一账号）。
func AccountMatchesSteamID(acc Account, activeSteamID string) bool {
	activeSteamID = strings.TrimSpace(activeSteamID)
	if activeSteamID == "" {
		return false
	}
	for _, b := range acc.Bindings {
		if b.Channel == auth.ChannelSteam && strings.TrimSpace(b.PlayerID) == activeSteamID {
			return true
		}
	}
	return false
}

// ListAccounts 返回全部账号，并计算各绑定渠道凭证状态、当前 Steam 冲突标记与同 TgcUUID 重复账号提示。
func (s *Store) ListAccounts() ([]Account, error) {
	s.mu.Lock()
	list, err := s.readAccountsLocked()
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}

	activeSteamID := win.DetectSteamStatus().SteamID64
	byUUID := make(map[string][]DuplicateRef)
	for i := range list {
		list[i].QualityMode = runtime.NormalizeQualityMode(list[i].QualityMode)
		list[i].MatchesCurrentSteam = AccountMatchesSteamID(list[i], activeSteamID)
		s.refreshAccountTokenState(&list[i])
		if list[i].TgcUUID != "" {
			byUUID[list[i].TgcUUID] = append(byUUID[list[i].TgcUUID], DuplicateRef{
				ID:    list[i].ID,
				Label: list[i].Label,
			})
		}
	}
	for i := range list {
		list[i].Duplicates = nil
		if list[i].TgcUUID != "" && len(byUUID[list[i].TgcUUID]) > 1 {
			for _, ref := range byUUID[list[i].TgcUUID] {
				if ref.ID != list[i].ID {
					list[i].Duplicates = append(list[i].Duplicates, ref)
				}
			}
		}
	}
	return list, nil
}

// UpsertFromOAuth 根据 OAuth 凭证与 TGC 云端档案自动建号、刷新已有绑定或向目标账号追加授权渠道。
// 当新增账号命中已有相同 TgcUUID 时，返回 duplicateOf 提醒前端询问用户是否合并。
func (s *Store) UpsertFromOAuth(targetAccountID string, cred *auth.Credential, profile *auth.TgcProfile) (Account, *DuplicateRef, error) {
	if cred == nil || cred.Channel == "" || cred.PlayerID == "" {
		return Account{}, nil, errors.New("OAuth 凭证不完整")
	}
	now := time.Now().Format("2006-01-02 15:04:05")
	alias := trimRunes(strings.TrimSpace(cred.Alias), 24)
	tgcUUID := ""
	if profile != nil {
		tgcUUID = strings.TrimSpace(profile.TgcUUID)
	}

	s.mu.Lock()
	list, err := s.readAccountsLocked()
	if err != nil {
		s.mu.Unlock()
		return Account{}, nil, err
	}

	// 1. 若指定了 targetAccountID（绑定/授权某个已有账号的渠道），优先在目标账号上执行校验与更新
	if targetAccountID != "" {
		for i := range list {
			if list[i].ID != targetAccountID {
				continue
			}
			if tgcUUID != "" && list[i].TgcUUID != "" && list[i].TgcUUID != tgcUUID {
				s.mu.Unlock()
				return Account{}, nil, errors.New("该渠道属于另一个光遇账号（UUID 不一致），请改用「添加账号」")
			}
			if tgcUUID != "" && list[i].TgcUUID == "" {
				list[i].TgcUUID = tgcUUID
			}
			upsertAuthorizedBinding(&list[i], cred.Channel, cred.PlayerID, alias, cred.AuthRoute, now)
			applyServerLinks(&list[i], profile)
			list[i].LastLoginAt = now
			list[i].LastError = ""
			if err := s.writeAccountsLocked(list); err != nil {
				s.mu.Unlock()
				return Account{}, nil, err
			}
			acc := list[i]
			dup := findDuplicateByUUID(list, acc.ID, acc.TgcUUID)
			s.mu.Unlock()
			_ = s.SaveCredential(acc.ID, cred.Channel, cred)
			s.refreshAccountTokenState(&acc)
			return acc, dup, nil
		}
		s.mu.Unlock()
		return Account{}, nil, errors.New("未找到要绑定的目标账号")
	}

	// 2. 新增账号场景：先检查是否已存在相同的本机已授权 (Channel, PlayerID)，避免重复建号
	for i := range list {
		for j := range list[i].Bindings {
			b := &list[i].Bindings[j]
			if b.Channel == cred.Channel && b.PlayerID == cred.PlayerID && (b.Authorized || b.LastLoginAt != "") {
				if alias != "" {
					b.Alias = alias
				}
				if cred.AuthRoute != "" {
					b.AuthRoute = cred.AuthRoute
				}
				b.Authorized = true
				b.LastLoginAt = now
				b.LastError = ""
				if tgcUUID != "" && list[i].TgcUUID == "" {
					list[i].TgcUUID = tgcUUID
				}
				applyServerLinks(&list[i], profile)
				list[i].LastLoginAt = now
				list[i].LastError = ""
				if err := s.writeAccountsLocked(list); err != nil {
					s.mu.Unlock()
					return Account{}, nil, err
				}
				acc := list[i]
				dup := findDuplicateByUUID(list, acc.ID, acc.TgcUUID)
				s.mu.Unlock()
				_ = s.SaveCredential(acc.ID, cred.Channel, cred)
				s.refreshAccountTokenState(&acc)
				return acc, dup, nil
			}
		}
	}

	// 3. 新建账号：优先采用规范唯一的 TgcUUID 作为账号 ID（若该 UUID 已被另一条账号占用，则回退派生 ID 并返回 duplicateOf 提示合并）
	var dup *DuplicateRef
	if tgcUUID != "" {
		dup = findDuplicateByUUID(list, "", tgcUUID)
	}
	id := tgcUUID
	if id == "" || hasAccountID(list, id) {
		id = deriveAccountID(cred.Channel, cred.PlayerID)
	}
	label := alias
	if label == "" && profile != nil {
		for _, lk := range profile.Links {
			if a := trimRunes(strings.TrimSpace(lk.Alias), 24); a != "" {
				label = a
				break
			}
		}
	}
	if label == "" {
		short := cred.PlayerID
		if len(short) > 6 {
			short = short[:6]
		}
		label = fmt.Sprintf("%s · %s", cred.Channel, short)
	}
	acc := Account{
		ID:          id,
		Label:       label,
		Channel:     cred.Channel,
		TgcUUID:     tgcUUID,
		CreatedAt:   now,
		LastLoginAt: now,
		Bindings: []ChannelBinding{{
			Channel:     cred.Channel,
			PlayerID:    cred.PlayerID,
			Alias:       alias,
			AuthRoute:   cred.AuthRoute,
			Authorized:  true,
			LastLoginAt: now,
		}},
	}
	applyServerLinks(&acc, profile)
	list = append(list, acc)
	if err := s.writeAccountsLocked(list); err != nil {
		s.mu.Unlock()
		return Account{}, nil, err
	}
	s.mu.Unlock()
	_ = s.SaveCredential(acc.ID, cred.Channel, cred)
	s.refreshAccountTokenState(&acc)
	return acc, dup, nil
}

// ApplyTgcProfile 将直连 /account/auth/login 拿到的 TgcUUID 与全部云端关联渠道同步到指定账号。
func (s *Store) ApplyTgcProfile(accountID string, profile *auth.TgcProfile) (Account, *DuplicateRef, error) {
	if accountID == "" || profile == nil {
		return Account{}, nil, errors.New("云端关联信息为空")
	}
	s.mu.Lock()
	list, err := s.readAccountsLocked()
	if err != nil {
		s.mu.Unlock()
		return Account{}, nil, err
	}
	for i := range list {
		if list[i].ID != accountID {
			continue
		}
		if uuid := strings.TrimSpace(profile.TgcUUID); uuid != "" {
			list[i].TgcUUID = uuid
		}
		applyServerLinks(&list[i], profile)
		if err := s.writeAccountsLocked(list); err != nil {
			s.mu.Unlock()
			return Account{}, nil, err
		}
		acc := list[i]
		dup := findDuplicateByUUID(list, acc.ID, acc.TgcUUID)
		s.mu.Unlock()
		s.refreshAccountTokenState(&acc)
		return acc, dup, nil
	}
	s.mu.Unlock()
	return Account{}, nil, errors.New("未找到指定账号")
}

func upsertAuthorizedBinding(acc *Account, ch auth.Channel, playerID, alias string, route auth.RouteKind, now string) {
	for j := range acc.Bindings {
		if acc.Bindings[j].Channel == ch {
			acc.Bindings[j].PlayerID = playerID
			if alias != "" {
				acc.Bindings[j].Alias = alias
			}
			if route != "" {
				acc.Bindings[j].AuthRoute = route
			}
			acc.Bindings[j].Authorized = true
			acc.Bindings[j].LastLoginAt = now
			acc.Bindings[j].LastError = ""
			return
		}
	}
	acc.Bindings = append(acc.Bindings, ChannelBinding{
		Channel:     ch,
		PlayerID:    playerID,
		Alias:       alias,
		AuthRoute:   route,
		Authorized:  true,
		LastLoginAt: now,
	})
}

func applyServerLinks(acc *Account, profile *auth.TgcProfile) {
	if profile == nil || len(profile.Links) == 0 {
		return
	}
	idxByCh := make(map[auth.Channel]int, len(acc.Bindings))
	for i, b := range acc.Bindings {
		idxByCh[b.Channel] = i
	}
	for _, lk := range profile.Links {
		if lk.Channel == "" {
			continue
		}
		cleanAlias := trimRunes(strings.TrimSpace(lk.Alias), 24)
		if idx, ok := idxByCh[lk.Channel]; ok {
			if acc.Bindings[idx].PlayerID == "" && lk.PlayerID != "" {
				acc.Bindings[idx].PlayerID = lk.PlayerID
			}
			if acc.Bindings[idx].Alias == "" && cleanAlias != "" {
				acc.Bindings[idx].Alias = cleanAlias
			}
			continue
		}
		acc.Bindings = append(acc.Bindings, ChannelBinding{
			Channel:    lk.Channel,
			PlayerID:   lk.PlayerID,
			Alias:      cleanAlias,
			Authorized: false,
		})
		idxByCh[lk.Channel] = len(acc.Bindings) - 1
	}
}

func hasAccountID(list []Account, id string) bool {
	for _, a := range list {
		if a.ID == id {
			return true
		}
	}
	return false
}

func findDuplicateByUUID(list []Account, excludeID, uuid string) *DuplicateRef {
	if uuid == "" {
		return nil
	}
	for _, a := range list {
		if a.ID != excludeID && a.TgcUUID == uuid {
			return &DuplicateRef{ID: a.ID, Label: a.Label}
		}
	}
	return nil
}

// SetPrimaryChannel 将账号的某个已绑定渠道设为首选登录方式。
func (s *Store) SetPrimaryChannel(accountID string, ch auth.Channel) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readAccountsLocked()
	if err != nil {
		return Account{}, err
	}
	for i := range list {
		if list[i].ID != accountID {
			continue
		}
		found := false
		for _, b := range list[i].Bindings {
			if b.Channel == ch {
				if !b.Authorized && b.LastLoginAt == "" {
					return Account{}, fmt.Errorf("渠道 %s 尚未在本机授权，请先点击授权后再设为首选", ch)
				}
				found = true
				break
			}
		}
		if !found {
			return Account{}, fmt.Errorf("该账号未绑定渠道: %s", ch)
		}
		list[i].Channel = ch
		if err := s.writeAccountsLocked(list); err != nil {
			return Account{}, err
		}
		acc := list[i]
		s.refreshAccountTokenState(&acc)
		return acc, nil
	}
	return Account{}, errors.New("未找到指定账号")
}

// RemoveBinding 移除账号下的某个绑定渠道（至少保留 1 个渠道）。
func (s *Store) RemoveBinding(accountID string, ch auth.Channel) (Account, error) {
	s.mu.Lock()
	list, err := s.readAccountsLocked()
	if err != nil {
		s.mu.Unlock()
		return Account{}, err
	}
	for i := range list {
		if list[i].ID != accountID {
			continue
		}
		authCount := 0
		for _, b := range list[i].Bindings {
			if b.Authorized || b.LastLoginAt != "" {
				authCount++
			}
		}
		var targetBinding *ChannelBinding
		for j := range list[i].Bindings {
			if list[i].Bindings[j].Channel == ch {
				targetBinding = &list[i].Bindings[j]
				break
			}
		}
		if targetBinding == nil {
			s.mu.Unlock()
			return Account{}, fmt.Errorf("未绑定渠道: %s", ch)
		}
		if (targetBinding.Authorized || targetBinding.LastLoginAt != "") && authCount <= 1 {
			s.mu.Unlock()
			return Account{}, errors.New("至少保留一个已授权的登录方式，如需移除请直接删除账号")
		}
		next := make([]ChannelBinding, 0, len(list[i].Bindings))
		for _, b := range list[i].Bindings {
			if b.Channel != ch {
				next = append(next, b)
			}
		}
		list[i].Bindings = next
		if list[i].Channel == ch {
			for _, b := range next {
				if b.Authorized || b.LastLoginAt != "" {
					list[i].Channel = b.Channel
					break
				}
			}
		}
		if err := s.writeAccountsLocked(list); err != nil {
			s.mu.Unlock()
			return Account{}, err
		}
		acc := list[i]
		s.mu.Unlock()
		s.DeleteCredential(accountID, ch)
		_ = os.RemoveAll(s.ProfileDir(accountID, ch))
		s.refreshAccountTokenState(&acc)
		return acc, nil
	}
	s.mu.Unlock()
	return Account{}, errors.New("未找到指定账号")
}

// SetAccountTgcUUID 记录进服后从 Sky.log 提取到的跨渠道唯一游戏 UUID。
func (s *Store) SetAccountTgcUUID(accountID, uuid string) {
	uuid = strings.TrimSpace(uuid)
	if accountID == "" || uuid == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsLocked()
	if err != nil {
		return
	}
	for i := range list {
		if list[i].ID == accountID && list[i].TgcUUID != uuid {
			list[i].TgcUUID = uuid
			_ = s.writeAccountsLocked(list)
			return
		}
	}
}

// MergeAccounts 将 sourceID 账号的绑定渠道、标签、凭证与 Cookie 目录合并入 targetID，并删除 sourceID。
func (s *Store) MergeAccounts(targetID, sourceID string) (Account, error) {
	if targetID == "" || sourceID == "" || targetID == sourceID {
		return Account{}, errors.New("合并账号参数无效")
	}
	s.mu.Lock()
	list, err := s.readAccountsLocked()
	if err != nil {
		s.mu.Unlock()
		return Account{}, err
	}
	tIdx, sIdx := -1, -1
	for i := range list {
		if list[i].ID == targetID {
			tIdx = i
		} else if list[i].ID == sourceID {
			sIdx = i
		}
	}
	if tIdx < 0 || sIdx < 0 {
		s.mu.Unlock()
		return Account{}, errors.New("未找到待合并的账号")
	}

	target := list[tIdx]
	source := list[sIdx]
	idxByCh := make(map[auth.Channel]int, len(target.Bindings))
	for i, b := range target.Bindings {
		idxByCh[b.Channel] = i
	}
	var movedChannels []auth.Channel
	for _, sb := range source.Bindings {
		sbAuth := sb.Authorized || sb.LastLoginAt != ""
		if idx, exists := idxByCh[sb.Channel]; !exists {
			target.Bindings = append(target.Bindings, sb)
			idxByCh[sb.Channel] = len(target.Bindings) - 1
			if sbAuth {
				movedChannels = append(movedChannels, sb.Channel)
			}
		} else {
			tb := &target.Bindings[idx]
			tbAuth := tb.Authorized || tb.LastLoginAt != ""
			// 若目标账号该渠道仅为云端关联占位，而来源账号已在本机授权，则直接升级并迁移凭证与 Cookie！
			if !tbAuth && sbAuth {
				*tb = sb
				tb.Authorized = true
				movedChannels = append(movedChannels, sb.Channel)
			} else {
				if tb.PlayerID == "" && sb.PlayerID != "" {
					tb.PlayerID = sb.PlayerID
				}
				if tb.Alias == "" && sb.Alias != "" {
					tb.Alias = sb.Alias
				}
			}
		}
	}
	target.Tags = normalizeTags(append(append([]string{}, target.Tags...), source.Tags...))
	if target.TgcUUID == "" && source.TgcUUID != "" {
		target.TgcUUID = source.TgcUUID
	}

	next := make([]Account, 0, len(list)-1)
	for i := range list {
		if i == tIdx {
			next = append(next, target)
		} else if i != sIdx {
			next = append(next, list[i])
		}
	}
	if err := s.writeAccountsLocked(next); err != nil {
		s.mu.Unlock()
		return Account{}, err
	}
	s.mu.Unlock()

	for _, ch := range movedChannels {
		if cred, cErr := s.LoadCredential(sourceID, ch); cErr == nil && cred != nil {
			_ = s.SaveCredential(targetID, ch, cred)
		}
		srcProf := s.ProfileDir(sourceID, ch)
		dstProf := s.ProfileDir(targetID, ch)
		if _, err := os.Stat(srcProf); err == nil {
			_ = win.MoveOrReplaceProfileDir(srcProf, dstProf)
		}
	}
	_ = os.RemoveAll(s.AccountDir(sourceID))
	s.refreshAccountTokenState(&target)
	return target, nil
}

// UpdateAccount 更新账号别名、标签或单号启动偏好。
func (s *Store) UpdateAccount(id string, patch AccountPatch) (Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readAccountsLocked()
	if err != nil {
		return Account{}, err
	}
	for i := range list {
		if list[i].ID != id {
			continue
		}
		if patch.Label != nil {
			lbl := trimRunes(strings.TrimSpace(*patch.Label), 24)
			if lbl == "" {
				return Account{}, errors.New("账号备注不能为空")
			}
			list[i].Label = lbl
		}
		if patch.Tags != nil {
			list[i].Tags = normalizeTags(*patch.Tags)
		}
		if patch.QualityMode != nil {
			list[i].QualityMode = runtime.NormalizeQualityMode(*patch.QualityMode)
		}
		if patch.QualityFps != nil {
			list[i].QualityFps = *patch.QualityFps
		}
		if patch.DisplayMode != nil {
			list[i].DisplayMode = strings.TrimSpace(*patch.DisplayMode)
		}
		if patch.AutoEnterMode != nil {
			switch *patch.AutoEnterMode {
			case "on", "off":
				list[i].AutoEnterMode = *patch.AutoEnterMode
			default:
				list[i].AutoEnterMode = ""
			}
		}
		if err := s.writeAccountsLocked(list); err != nil {
			return Account{}, err
		}
		acc := list[i]
		s.refreshAccountTokenState(&acc)
		return acc, nil
	}
	return Account{}, errors.New("未找到指定账号")
}

// ReorderAccounts 按传入 ID 顺序重排账号列表（未包含的保持在末尾）。
func (s *Store) ReorderAccounts(ids []string) ([]Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.readAccountsLocked()
	if err != nil {
		return nil, err
	}
	byID := make(map[string]Account, len(list))
	for _, a := range list {
		byID[a.ID] = a
	}
	used := make(map[string]bool, len(list))
	out := make([]Account, 0, len(list))
	for _, id := range ids {
		if a, ok := byID[id]; ok && !used[id] {
			out = append(out, a)
			used[id] = true
		}
	}
	for _, a := range list {
		if !used[a.ID] {
			out = append(out, a)
		}
	}
	if err := s.writeAccountsLocked(out); err != nil {
		return nil, err
	}
	for i := range out {
		s.refreshAccountTokenState(&out[i])
	}
	return out, nil
}

// SetBindingError 记录指定账号及渠道的最近一次错误。
func (s *Store) SetBindingError(id string, ch auth.Channel, errMsg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.readAccountsLocked()
	if err != nil {
		return
	}
	for i := range list {
		if list[i].ID != id {
			continue
		}
		list[i].LastError = errMsg
		for j := range list[i].Bindings {
			if list[i].Bindings[j].Channel == ch {
				list[i].Bindings[j].LastError = errMsg
			}
		}
		break
	}
	_ = s.writeAccountsLocked(list)
}

// DeleteAccount 删除指定账号记录及其按 ID 隔离的全部本地数据目录。
func (s *Store) DeleteAccount(id string) error {
	s.mu.Lock()
	list, err := s.readAccountsLocked()
	if err != nil {
		s.mu.Unlock()
		return err
	}
	out := make([]Account, 0, len(list))
	for _, a := range list {
		if a.ID != id {
			out = append(out, a)
		}
	}
	if err := s.writeAccountsLocked(out); err != nil {
		s.mu.Unlock()
		return err
	}
	s.mu.Unlock()
	_ = os.RemoveAll(s.AccountDir(id))
	return nil
}

// ClearCache 清理可重建缓存（stubs、tmp-oauth、旧滚动日志及镜像游戏硬链接），保留账号/配置/凭证。
func (s *Store) ClearCache(mirrorRoot string) error {
	_ = os.RemoveAll(s.StubCacheDir())
	_ = os.RemoveAll(filepath.Join(s.baseDir, "tmp-oauth"))
	_ = os.Remove(filepath.Join(s.baseDir, "log.prev.txt"))
	if strings.TrimSpace(mirrorRoot) != "" {
		if entries, err := os.ReadDir(mirrorRoot); err == nil {
			for _, ent := range entries {
				if ent.IsDir() {
					_ = runtime.CleanMirrorBinaries(filepath.Join(mirrorRoot, ent.Name()))
				}
			}
		}
	}
	return nil
}

func deriveAccountID(ch auth.Channel, playerID string) string {
	sum := sha256.Sum256([]byte(string(ch) + ":" + playerID))
	return hex.EncodeToString(sum[:6])
}

func normalizeTags(tags []string) []string {
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, 8)
	for _, t := range tags {
		clean := trimRunes(strings.TrimSpace(t), 16)
		if clean == "" || seen[clean] {
			continue
		}
		seen[clean] = true
		out = append(out, clean)
		if len(out) >= 8 {
			break
		}
	}
	return out
}

func trimRunes(s string, maxRunes int) string {
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}
