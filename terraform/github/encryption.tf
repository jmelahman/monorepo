# State and saved plans are encrypted before they leave this machine, so the
# Actions secrets in secrets.tf aren't readable from the R2 bucket. Losing the
# passphrase loses the state; keep a copy in a password manager.
#
# direnv exports it from the login keyring (see ../.envrc); without it, tofu
# prompts. Store it once with:
#   head -c 32 /dev/urandom | base64 | secret-tool store --label='OpenTofu state passphrase' tofu state-passphrase
variable "state_passphrase" {
  type      = string
  sensitive = true
}

terraform {
  encryption {
    key_provider "pbkdf2" "passphrase" {
      passphrase = var.state_passphrase
    }

    method "aes_gcm" "passphrase" {
      keys = key_provider.pbkdf2.passphrase
    }

    # Reads the state written before encryption; drop it once an apply has
    # rewritten the state encrypted, and set enforced = true on state (it
    # forbids the unencrypted method, even as a fallback).
    method "unencrypted" "migrate" {}

    state {
      method = method.aes_gcm.passphrase

      fallback {
        method = method.unencrypted.migrate
      }
    }

    plan {
      method   = method.aes_gcm.passphrase
      enforced = true
    }
  }
}
