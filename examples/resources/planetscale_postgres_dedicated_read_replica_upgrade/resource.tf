resource "planetscale_postgres_dedicated_read_replica_upgrade" "my_upgrade" {
  organization           = "my-organization"
  database               = "my-database"
  branch                 = "main"
  dedicated_read_replica = "my-replica"
  postgres_major_version = "18"
}

output "upgraded_branch_id" {
  value = planetscale_postgres_dedicated_read_replica_upgrade.my_upgrade.upgraded_branch_id
}

# After the apply, import the new branch with the ID from the output above.
# Leave major_version unset on the imported branch: it is a create-only input,
# and setting it plans a replacement of the branch.
#
# import {
#   to = planetscale_postgres_branch.upgraded
#   id = jsonencode({
#     organization = "my-organization"
#     database     = "my-database"
#     id           = "<upgraded_branch_id>"
#   })
# }
#
# resource "planetscale_postgres_branch" "upgraded" {
#   organization = "my-organization"
#   database     = "my-database"
#   name         = "my-replica"
#   cluster_size = "PS_10_AWS_ARM"
# }
