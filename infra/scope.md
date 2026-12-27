---
schema_version: 3
repository: marcfargas/go-mapi
repository_id: '1141455240'
owner_id: '10505'
ref: refs/heads/main
environment: default
infrastructure_path: infra
grants:
  - caller_owner_id: '276223579'
    caller_repository_id: '1508627601'
    refs: [refs/heads/main]
    events: [push, workflow_dispatch]
    workflows: [chispa-sideral/go-mapi-hq/.github/workflows/export-go-mapi.yml@refs/heads/main]
    runner_environment: self-hosted
    permissions:
      contents: write
      workflows: write
---
## Editing this file
This file sets limits; the HCL is the inventory. Edit it only when a
change crosses a limit, and tell the owner which limit and why.
- Write: accounts, projects and zones; identities, their owners and
  privileges; public exposure; who receives credentials; data retention;
  maximum size, count and spend; which kinds of resource may be imported,
  replaced, destroyed or released from state; what is forbidden.
- Leave out: resource addresses, versions, sizes within a limit, how
  things work, history, finished work. Delete these when you find them.
Never remove a prohibition to save space.

## Limits
Only the export workflow named above may request a token to publish
go-mapi contents and GitHub Actions workflows to main. The export must
preserve this document and its signature. No infrastructure changes
are authorized.
