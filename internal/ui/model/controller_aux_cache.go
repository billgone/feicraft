package model

const (
	maxResolvedNames       = 4096
	maxResolvedProfiles    = 2048
	maxMemberAttempts      = 4096
	maxProfileFailures     = 1024
	maxProfileGenerations  = 4096
	maxStateRefreshEntries = 4096
)

// syncFIFO 记录新键并淘汰最旧项；已经存在于 order 的键保持原顺序。
// 同批次直接写入 map 的键按 map 遍历补入，仅用于硬上限保护。
func syncFIFO[V any](order []string, values map[string]V, limit int) []string {
	seen := make(map[string]struct{}, len(values))
	out := make([]string, 0, len(values))
	for _, key := range order {
		if _, ok := values[key]; !ok {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, key)
	}
	for key := range values {
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			out = append(out, key)
		}
	}
	if len(out) > limit {
		drop := len(out) - limit
		for _, key := range out[:drop] {
			delete(values, key)
		}
		out = out[drop:]
	}
	return out
}

func (c *Controller) enforceAuxiliaryCacheLimitsLocked() {
	c.resolvedNameOrder = syncFIFO(c.resolvedNameOrder, c.resolvedNames, maxResolvedNames)
	c.resolvedProfileOrder = syncFIFO(c.resolvedProfileOrder, c.resolvedProfiles, maxResolvedProfiles)
	c.memberAttemptOrder = syncFIFO(c.memberAttemptOrder, c.memberAttempts, maxMemberAttempts)
	c.profileFailureOrder = syncFIFO(c.profileFailureOrder, c.profileFailures, maxProfileFailures)
	c.profileGenOrder = syncFIFO(c.profileGenOrder, c.profileGen, maxProfileGenerations)
	c.stateRefreshOrder = syncFIFO(c.stateRefreshOrder, c.stateRefreshGen, maxStateRefreshEntries)
	for userID := range c.profileGen {
		if _, ok := c.resolvedProfiles[userID]; !ok {
			delete(c.profileGen, userID)
		}
	}
}
