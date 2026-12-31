# Inbound bundles

Open **Groups → Inbound bundles → New bundle**. Choose a name, one or more inbounds and the clients who should use them. You can also copy the current members of a client group. Later changes to that group label do not change the bundle.

Choose **Preview changes** to see how many clients and individual links would change, then **Save**. A client can use multiple bundles. Existing manual assignments and overlapping grants are preserved. Explicitly attaching the same client to a bundle-managed inbound makes that assignment manual, so deleting the bundle will keep it.

For example, Basic grants Paris and Frankfurt. Travel grants Frankfurt and Tokyo. A client with both bundles and a manual London assignment has four inbounds. Disabling Travel removes Tokyo only. Adding Oslo to Basic grants Oslo to every Basic member.

## Editing and recovery

- Change a bundle to update access for all its members. Switch off **Enabled** to suspend the grants while keeping the selections.
- Remove the client from the bundle to stop inheriting access. Removing only the individual link in the client editor allows the next sync to restore it.
- Deleting a bundle removes its unique grants and keeps the clients, their credentials and usage records. A client can be left with no inbounds.
- The preview includes any pending membership changes across all bundles. If another edit changes the preview, reopen the list and preview again.
- The panel saves the policy before applying membership changes. It retries outstanding local changes every two minutes, including after a restart. A persistent validation error requires correcting the client or inbound. Remote delivery uses the normal node synchronization queue. Check the Nodes page for pending pushes.
- A single bundle can contain up to 500 inbounds and 100,000 client/inbound pairs. Use multiple bundles for larger groups.

## API

All three routes require authenticated panel access. Use the panel's API reference for sample payloads.

1. Read `GET /panel/api/clients/inboundBundles` to see eligible clients and inbounds, bundle IDs and revisions.
2. Send `POST /panel/api/clients/inboundBundles/preview` with a `bundle` object and a `delete` boolean. Set ID to zero to create a bundle. For edits and deletions supply its current ID and revision.
3. Repeat the same body at `POST /panel/api/clients/inboundBundles/apply`, adding the returned `token` at the top level. A `deferred` response means the policy is saved and membership changes are still running. Check `pending` on the list route for outstanding local changes. A completed request may also have a nonzero `failed` count or a `nodePending` flag. Check node sync separately before assuming all clients have received the new configuration.

## Concurrent changes and nodes

Bundle updates run one at a time on the coordinating panel. During an active update, retry another edit after the first finishes. The preview expires when an affected inbound configuration changes. A failed batch is split to isolate invalid clients. Valid members can receive access while the panel retries outstanding changes.

Manage bundles on the panel that owns the inbound. Remote nodes receive effective membership through normal sync. They do not inherit an independent bundle policy. The editor loads the client catalog when opened, so opening it can take longer on large panels.
