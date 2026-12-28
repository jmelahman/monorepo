package kanbantoml

// merge combines project (low priority) and user (high priority) into one
// File. Each scalar field falls through unless the user set it; tasks merge
// by label.
func merge(project, user File) File {
	out := File{}

	out.Board = mergeBoard(project.Board, user.Board)
	out.Server = mergeServer(project.Server, user.Server)
	out.Harness = mergeHarness(project.Harness, user.Harness)
	out.Agents = mergeAgents(project.Agents, user.Agents)
	out.Sync = mergeSync(project.Sync, user.Sync)
	out.Merge = mergeMerge(project.Merge, user.Merge)
	out.Worktrees = mergeWorktrees(project.Worktrees, user.Worktrees)
	out.Git = mergeGit(project.Git, user.Git)
	out.Plans = mergePlans(project.Plans, user.Plans)
	out.Branches = mergeBranches(project.Branches, user.Branches)
	out.Sandbox = mergeSandbox(project.Sandbox, user.Sandbox)
	out.Errors = mergeErrors(project.Errors, user.Errors)
	out.Decision = mergeDecision(project.Decision, user.Decision)
	out.Disk = mergeDisk(project.Disk, user.Disk)
	out.DevToolbar = mergeDevToolbar(project.DevToolbar, user.DevToolbar)
	out.Tasks = mergeTasks(project.Tasks, user.Tasks)

	return out
}

// mergeSinglePtrField merges a config section that carries a single pointer
// field, with the user value winning over the project value when set. Returns
// nil when both inputs are nil. get/set access the lone field; a nil field
// (== zero) means "unset", matching the per-section merge rules.
func mergeSinglePtrField[S any, F comparable](p, u *S, zero F, get func(*S) F, set func(*S, F)) *S {
	if p == nil && u == nil {
		return nil
	}
	out := new(S)
	if p != nil {
		set(out, get(p))
	}
	if u != nil {
		if v := get(u); v != zero {
			set(out, v)
		}
	}
	return out
}

func mergeBoard(p, u *BoardSection) *BoardSection {
	return mergeSinglePtrField(p, u, (*string)(nil),
		func(s *BoardSection) *string { return s.Default },
		func(s *BoardSection, v *string) { s.Default = v })
}

func mergeServer(p, u *ServerSection) *ServerSection {
	if p == nil && u == nil {
		return nil
	}
	if u != nil {
		return &ServerSection{AllowedHosts: append([]string(nil), u.AllowedHosts...)}
	}
	return &ServerSection{AllowedHosts: append([]string(nil), p.AllowedHosts...)}
}

func mergeWorktrees(p, u *WorktreesSection) *WorktreesSection {
	return mergeSinglePtrField(p, u, (*string)(nil),
		func(s *WorktreesSection) *string { return s.Root },
		func(s *WorktreesSection, v *string) { s.Root = v })
}

func mergeAgents(p, u *AgentsSection) *AgentsSection {
	return mergeSinglePtrField(p, u, (*string)(nil),
		func(s *AgentsSection) *string { return s.BinDir },
		func(s *AgentsSection, v *string) { s.BinDir = v })
}

func mergeGit(p, u *GitSection) *GitSection {
	return mergeSinglePtrField(p, u, (*bool)(nil),
		func(s *GitSection) *bool { return s.SignCommits },
		func(s *GitSection, v *bool) { s.SignCommits = v })
}

func mergeDevToolbar(p, u *DevToolbarSection) *DevToolbarSection {
	return mergeSinglePtrField(p, u, (*bool)(nil),
		func(s *DevToolbarSection) *bool { return s.Enabled },
		func(s *DevToolbarSection, v *bool) { s.Enabled = v })
}

func mergePlans(p, u *PlansSection) *PlansSection {
	return mergeSinglePtrField(p, u, (*string)(nil),
		func(s *PlansSection) *string { return s.Dir },
		func(s *PlansSection, v *string) { s.Dir = v })
}

func mergeBranches(p, u *BranchesSection) *BranchesSection {
	return mergeSinglePtrField(p, u, (*string)(nil),
		func(s *BranchesSection) *string { return s.Prefix },
		func(s *BranchesSection, v *string) { s.Prefix = v })
}

func mergeErrors(p, u *ErrorsSection) *ErrorsSection {
	if p == nil && u == nil {
		return nil
	}
	out := ErrorsSection{}
	if p != nil {
		out.Enabled = p.Enabled
		out.BoardName = p.BoardName
		out.NotifyStaff = p.NotifyStaff
		out.NotifyBoard = p.NotifyBoard
	}
	if u != nil {
		if u.Enabled != nil {
			out.Enabled = u.Enabled
		}
		if u.BoardName != nil {
			out.BoardName = u.BoardName
		}
		if u.NotifyStaff != nil {
			out.NotifyStaff = u.NotifyStaff
		}
		if u.NotifyBoard != nil {
			out.NotifyBoard = u.NotifyBoard
		}
	}
	return &out
}

func mergeDecision(p, u *DecisionSection) *DecisionSection {
	if p == nil && u == nil {
		return nil
	}
	out := DecisionSection{}
	merge := func(dst **string, get func(*DecisionSection) *string) {
		if p != nil && get(p) != nil {
			*dst = get(p)
		}
		if u != nil && get(u) != nil {
			*dst = get(u)
		}
	}
	merge(&out.Backend, func(s *DecisionSection) *string { return s.Backend })
	merge(&out.Endpoint, func(s *DecisionSection) *string { return s.Endpoint })
	merge(&out.AccountID, func(s *DecisionSection) *string { return s.AccountID })
	merge(&out.Model, func(s *DecisionSection) *string { return s.Model })
	merge(&out.IdleCapacityCooldown, func(s *DecisionSection) *string { return s.IdleCapacityCooldown })
	merge(&out.ReadyStallAfter, func(s *DecisionSection) *string { return s.ReadyStallAfter })
	merge(&out.Timeout, func(s *DecisionSection) *string { return s.Timeout })
	merge(&out.FinishedTimeout, func(s *DecisionSection) *string { return s.FinishedTimeout })
	merge(&out.ErrorTimeout, func(s *DecisionSection) *string { return s.ErrorTimeout })
	merge(&out.CheckinTimeout, func(s *DecisionSection) *string { return s.CheckinTimeout })
	merge(&out.CheckinTotalTimeout, func(s *DecisionSection) *string { return s.CheckinTotalTimeout })
	if p != nil && p.CapacityAlertsEnabled != nil {
		out.CapacityAlertsEnabled = p.CapacityAlertsEnabled
	}
	if u != nil && u.CapacityAlertsEnabled != nil {
		out.CapacityAlertsEnabled = u.CapacityAlertsEnabled
	}
	if p != nil && p.SreThreshold != nil {
		out.SreThreshold = p.SreThreshold
	}
	if u != nil && u.SreThreshold != nil {
		out.SreThreshold = u.SreThreshold
	}
	if p != nil && p.CheckinProgressingThreshold != nil {
		out.CheckinProgressingThreshold = p.CheckinProgressingThreshold
	}
	if u != nil && u.CheckinProgressingThreshold != nil {
		out.CheckinProgressingThreshold = u.CheckinProgressingThreshold
	}
	if p != nil && p.PermissionThreshold != nil {
		out.PermissionThreshold = p.PermissionThreshold
	}
	if u != nil && u.PermissionThreshold != nil {
		out.PermissionThreshold = u.PermissionThreshold
	}
	return &out
}

func mergeDisk(p, u *DiskSection) *DiskSection {
	if p == nil && u == nil {
		return nil
	}
	out := DiskSection{}
	if p != nil {
		out.WarnFreeGB = p.WarnFreeGB
		out.WarnFreePercent = p.WarnFreePercent
	}
	if u != nil {
		if u.WarnFreeGB != nil {
			out.WarnFreeGB = u.WarnFreeGB
		}
		if u.WarnFreePercent != nil {
			out.WarnFreePercent = u.WarnFreePercent
		}
	}
	return &out
}

func mergeHarness(p, u *HarnessSection) *HarnessSection {
	out := mergeSinglePtrField(p, u, (*string)(nil),
		func(s *HarnessSection) *string { return s.ID },
		func(s *HarnessSection, v *string) { s.ID = v })
	if p != nil {
		out.AgyWorkerModel = p.AgyWorkerModel
	}
	if u != nil && u.AgyWorkerModel != nil {
		out.AgyWorkerModel = u.AgyWorkerModel
	}
	if model := mergeSinglePtrField(p, u, (*string)(nil),
		func(s *HarnessSection) *string { return s.OpencodeModel },
		func(s *HarnessSection, v *string) { s.OpencodeModel = v }); model != nil {
		out.OpencodeModel = model.OpencodeModel
	}
	if model := mergeSinglePtrField(p, u, (*string)(nil),
		func(s *HarnessSection) *string { return s.CodexWorkerModel },
		func(s *HarnessSection, v *string) { s.CodexWorkerModel = v }); model != nil {
		out.CodexWorkerModel = model.CodexWorkerModel
	}
	if model := mergeSinglePtrField(p, u, (*string)(nil),
		func(s *HarnessSection) *string { return s.CodexDirectorModel },
		func(s *HarnessSection, v *string) { s.CodexDirectorModel = v }); model != nil {
		out.CodexDirectorModel = model.CodexDirectorModel
	}
	if model := mergeSinglePtrField(p, u, (*string)(nil),
		func(s *HarnessSection) *string { return s.CodexModel },
		func(s *HarnessSection, v *string) { s.CodexModel = v }); model != nil {
		out.CodexModel = model.CodexModel
	}
	return out
}

func mergeSync(p, u *SyncSection) *SyncSection {
	if p == nil && u == nil {
		return nil
	}
	out := SyncSection{}
	if p != nil {
		out.AllowRebase = p.AllowRebase
		out.AllowMerge = p.AllowMerge
	}
	if u != nil {
		if u.AllowRebase != nil {
			out.AllowRebase = u.AllowRebase
		}
		if u.AllowMerge != nil {
			out.AllowMerge = u.AllowMerge
		}
	}
	return &out
}

func mergeMerge(p, u *MergeSection) *MergeSection {
	if p == nil && u == nil {
		return nil
	}
	out := MergeSection{}
	if p != nil {
		out.AllowMergeCommit = p.AllowMergeCommit
		out.AllowSquash = p.AllowSquash
		out.AllowRebase = p.AllowRebase
		out.AICommitMessage = p.AICommitMessage
		out.DefaultStrategy = p.DefaultStrategy
	}
	if u != nil {
		if u.AllowMergeCommit != nil {
			out.AllowMergeCommit = u.AllowMergeCommit
		}
		if u.AllowSquash != nil {
			out.AllowSquash = u.AllowSquash
		}
		if u.AllowRebase != nil {
			out.AllowRebase = u.AllowRebase
		}
		if u.AICommitMessage != nil {
			out.AICommitMessage = u.AICommitMessage
		}
		if u.DefaultStrategy != nil {
			out.DefaultStrategy = u.DefaultStrategy
		}
	}
	return &out
}

func mergeSandbox(p, u *SandboxSection) *SandboxSection {
	if p == nil && u == nil {
		return nil
	}
	out := SandboxSection{}
	for _, s := range []*SandboxSection{p, u} {
		if s == nil {
			continue
		}
		out.Binds = append(out.Binds, s.Binds...)
		out.ROBinds = append(out.ROBinds, s.ROBinds...)
		out.InheritEnv = append(out.InheritEnv, s.InheritEnv...)
		for k, v := range s.Env {
			if out.Env == nil {
				out.Env = map[string]string{}
			}
			out.Env[k] = v
		}
		if s.Enabled != nil {
			out.Enabled = s.Enabled
		}
		if s.Profile != nil {
			out.Profile = s.Profile
		}
		if s.NixDevelop != nil {
			out.NixDevelop = s.NixDevelop
		}
	}
	return &out
}

func mergeTasks(project, user []TaskEntry) []TaskEntry {
	if len(project) == 0 && len(user) == 0 {
		return nil
	}
	byLabel := make(map[string]int, len(project))
	out := make([]TaskEntry, 0, len(project)+len(user))
	for _, t := range project {
		byLabel[t.Label] = len(out)
		out = append(out, t)
	}
	for _, t := range user {
		if idx, ok := byLabel[t.Label]; ok {
			out[idx] = t
			continue
		}
		byLabel[t.Label] = len(out)
		out = append(out, t)
	}
	return out
}
