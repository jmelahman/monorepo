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
      description  = "A free, open cycling sim in Unreal Engine 5"
      homepage_url = "https://veloverse.app"
      topics       = ["cycling", "game", "indoor-cycling", "simulator", "smart-trainer", "unreal-engine"]
    }
  }

  veloverse_repositories = {
    for name in local.veloverse_names :
    name => merge(local.defaults, lookup(local.veloverse_overrides, name, {}))
  }
}

# Unlike repositories.tf, existing repositories aren't adopted automatically:
# search refuses an organization with no repositories, and the organization
# data source needs a token that can read members' emails. Terraform creates
# these repositories; to adopt one made by hand, add import blocks for its
# github_repository and github_repository_vulnerability_alerts.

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

  bypass_actors {
    actor_id    = 5 # the admin role
    actor_type  = "RepositoryRole"
    bypass_mode = "always"
  }

  rules {
    creation         = true
    deletion         = true
    non_fast_forward = true
    update           = true
  }
}

data "github_user" "veloverse_maintainer" {
  provider = github.veloverse
  username = "jmelahman"
}

# Gates the self-hosted Linux release workflow and signing key secret behind
# explicit maintainer approval, restricted to `master` and `v*` tags.
resource "github_repository_environment" "veloverse_release" {
  provider = github.veloverse

  repository  = github_repository.veloverse["Veloverse"].name
  environment = "release"

  reviewers {
    users = [data.github_user.veloverse_maintainer.id]
  }

  deployment_branch_policy {
    protected_branches     = false
    custom_branch_policies = true
  }
}

resource "github_repository_environment_deployment_policy" "veloverse_release_tags" {
  provider = github.veloverse

  repository  = github_repository.veloverse["Veloverse"].name
  environment = github_repository_environment.veloverse_release.environment
  tag_pattern = "v*"
}

resource "github_repository_environment_deployment_policy" "veloverse_release_master" {
  provider = github.veloverse

  repository     = github_repository.veloverse["Veloverse"].name
  environment    = github_repository_environment.veloverse_release.environment
  branch_pattern = "master"
}

# Hybrid Ed25519 + ML-DSA-65 release signing key for the `release` environment.
# OpenTofu only ever sees ciphertext encrypted with GitHub's environment public key:
#
#   export TF_VAR_veloverse_sign_key_json=$(
#     gh secret set VELOVERSE_SIGN_KEY_JSON --env release --no-store -R Veloverse/Veloverse \
#       < ~/.config/veloverse/release-signing-pq.json
#   )
#   tofu apply
variable "veloverse_sign_key_json" {
  description = "VELOVERSE_SIGN_KEY_JSON for Veloverse/Veloverse `release` environment, encrypted by `gh secret set --env release --no-store`."
  type        = string
  sensitive   = true
  default     = "AA=="
}

data "github_actions_environment_public_key" "veloverse_release" {
  provider = github.veloverse

  repository  = github_repository.veloverse["Veloverse"].name
  environment = github_repository_environment.veloverse_release.environment
}

data "github_actions_environment_secrets" "veloverse_release" {
  provider = github.veloverse

  name        = github_repository.veloverse["Veloverse"].name
  environment = github_repository_environment.veloverse_release.environment
}

resource "github_actions_environment_secret" "veloverse_sign_key_json" {
  provider = github.veloverse

  repository      = github_repository.veloverse["Veloverse"].name
  environment     = github_repository_environment.veloverse_release.environment
  secret_name     = "VELOVERSE_SIGN_KEY_JSON"
  key_id          = data.github_actions_environment_public_key.veloverse_release.key_id
  value_encrypted = var.veloverse_sign_key_json

  lifecycle {
    precondition {
      condition = (
        var.veloverse_sign_key_json != "AA==" ||
        contains(data.github_actions_environment_secrets.veloverse_release.secrets[*].name, "VELOVERSE_SIGN_KEY_JSON")
      )
      error_message = "Set TF_VAR_veloverse_sign_key_json to create the secret; see veloverse.tf."
    }
    ignore_changes = [key_id, value_encrypted]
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
