# An owner of the GitHub account has ticked both for the org in Settings, and
# acme/api there as one that agents may write to.
resource "tex_project_repositories" "security" {
  project = "Security"
  read    = ["acme/docs"]
  write   = ["acme/api"]
}
