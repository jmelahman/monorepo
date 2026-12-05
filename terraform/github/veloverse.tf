# The Veloverse organisation's repositories, mirrored from subtrees whose
# remote is under github.com/Veloverse. A provider serves one owner, so they
# take blocks of their own, with repositories.tf's defaults.
#
# Not settable here: the provider has no resource for the fork pull request
# approval policy, which the self-hosted Windows runner needs at "all external
# contributors" (veloverse/docs/windows-build.md), nor for the Default runner
# group's access to public repositories.
provider "github" {
  alias = "veloverse"
  owner = "Veloverse"
}

locals {
  veloverse_names = toset([
    for m in regexall(
      "remote = git@github.com:Veloverse/([^\\s]+)",
      file("${path.module}/../../.config/git-orchard/subtrees"),
    ) : trimsuffix(m[0], ".git")
  ])

  veloverse_overrides = {
    Veloverse = {
      description = "A free, open cycling sim in Unreal Engine 5"
      topics      = ["cycling", "game", "indoor-cycling", "simulator", "smart-trainer", "unreal-engine"]
    }
  }

  veloverse_repositories = {
    for name in local.veloverse_names :
    name => merge(local.defaults, lookup(local.veloverse_overrides, name, {}))
  }

  veloverse_existing = [for r in data.github_organization.veloverse.repositories : split("/", r)[1]]
  veloverse_adopted = {
    for name, repo in local.veloverse_repositories : name => repo
    if contains(local.veloverse_existing, name)
  }
}

# Not github_repositories: search refuses an organization with no
# repositories yet. Archived ones stay in the list, so they're adopted rather
# than created again.
data "github_organization" "veloverse" {
  provider = github.veloverse
  name     = "Veloverse"
}

import {
  for_each = local.veloverse_adopted
  provider = github.veloverse
  to       = github_repository.veloverse[each.key]
  id       = each.key
}

resource "github_repository" "veloverse" {
  provider = github.veloverse
  for_each = local.veloverse_repositories

  name                        = each.key
  visibility                  = "public"
  description                 = each.value.description
  homepage_url                = each.value.homepage_url
  topics                      = each.value.topics
  is_template                 = each.value.is_template
  has_issues                  = each.value.has_issues
  has_projects                = each.value.has_projects
  has_wiki                    = each.value.has_wiki
  has_discussions             = each.value.has_discussions
  allow_merge_commit          = each.value.allow_merge_commit
  allow_squash_merge          = each.value.allow_squash_merge
  allow_rebase_merge          = each.value.allow_rebase_merge
  allow_auto_merge            = each.value.allow_auto_merge
  allow_update_branch         = each.value.allow_update_branch
  delete_branch_on_merge      = each.value.delete_branch_on_merge
  squash_merge_commit_title   = each.value.squash_merge_commit_title
  squash_merge_commit_message = each.value.squash_merge_commit_message
  merge_commit_title          = each.value.merge_commit_title
  merge_commit_message        = each.value.merge_commit_message

  security_and_analysis {
    secret_scanning {
      status = each.value.security ? "enabled" : "disabled"
    }
    secret_scanning_push_protection {
      status = each.value.security ? "enabled" : "disabled"
    }
  }

  # Removing a subtree should never delete its repository.
  archive_on_destroy = true

  lifecycle {
    prevent_destroy = true
    ignore_changes  = [template]
  }
}

import {
  for_each = local.veloverse_adopted
  provider = github.veloverse
  to       = github_repository_vulnerability_alerts.veloverse[each.key]
  id       = each.key
}

resource "github_repository_vulnerability_alerts" "veloverse" {
  provider = github.veloverse
  for_each = local.veloverse_repositories

  repository = github_repository.veloverse[each.key].name
  enabled    = each.value.security
}

resource "github_repository_ruleset" "veloverse_tags" {
  provider = github.veloverse
  for_each = local.veloverse_repositories

  repository  = github_repository.veloverse[each.key].name
  name        = "disallow tag clobbering"
  target      = "tag"
  enforcement = "active"

  conditions {
    ref_name {
      include = ["refs/tags/v*.*.*"]
      exclude = []
    }
  }

  rules {
    deletion         = true
    non_fast_forward = true
    update           = true
  }
}

# As in repositories.tf: admins bypass, so the mirror's pushes still land.
resource "github_repository_ruleset" "veloverse_default_branch" {
  provider = github.veloverse
  for_each = local.veloverse_repositories

  repository  = github_repository.veloverse[each.key].name
  name        = "protect default branch"
  target      = "branch"
  enforcement = "active"

  conditions {
    ref_name {
      include = ["~DEFAULT_BRANCH"]
      exclude = []
    }
  }

  bypass_actors {
    actor_id    = 5 # the admin role
    actor_type  = "RepositoryRole"
    bypass_mode = "always"
  }

  rules {
    deletion         = true
    non_fast_forward = true
  }
}
