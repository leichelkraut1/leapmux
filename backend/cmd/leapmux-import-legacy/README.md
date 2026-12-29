# leapmux-import-legacy

This one-off tool copies the open chats of a LeapMux `0.0.1-dev 89f7a2a` installation into a new, empty one. Both installations must use SQLite.

The tool opens the old files read-only and works on copies of them in the temporary folder, so that folder needs space for the databases. You can run each part again: it skips what is already there.

## Run order

1. Stop the old Hub and all Workers. Copy `hub.db`, `encryption.key`, and the `worker.db` of each PC. Copy each `.db` file together with its `-wal` and `-shm` files, if they exist.
2. Install the new version into **empty** folders, with `.env` in place.
3. Start the Hub, sign in with Google, and register each PC. Then stop everything.
4. Build the tool from the root of the repository, for the server and for each PC:

   ```
   task prepare-backend-code
   cd backend
   go build -o leapmux-import-legacy ./cmd/leapmux-import-legacy
   ```

5. Run the Hub part once, on the server, under the account that runs the Hub. It needs the `worker.db` of every PC:

   ```
   leapmux-import-legacy hub \
     --old-hub old/hub.db --old-key old/encryption.key \
     --old-worker OLDID1=old/pc1/worker.db --worker OLDID1=NEWID1 \
     --old-worker OLDID2=old/pc2/worker.db --worker OLDID2=NEWID2 \
     --new-hub-dir HUB_DATA_DIR --owner you@example.com --out transfer.bin
   ```

   If several old accounts have workspaces, name yours with `--old-user USERNAME`.

6. Copy `transfer.bin` to each PC. Run the Worker part there, with the same old `worker.db`, under the account that runs the Worker:

   ```
   leapmux-import-legacy worker --old-worker old/worker.db --new-worker-dir WORKER_DATA_DIR --in transfer.bin
   ```

7. Start the Hub, then the Workers.

**Do not start a Worker between steps 5 and 6.** The Hub lists chats that the Worker does not have yet, and the Worker can retire them. If that happens, a second run of the Hub part reports `chat whose tab was closed or retired in the new Hub`. To recover the chats, start again from step 2 with an empty new Hub and empty new Workers.

`HUB_DATA_DIR` and `WORKER_DATA_DIR` are the data folders of the new installation: the folders that hold the new `hub.db` and the new `worker.db`.

The ID of a Worker is `worker_id` in a file of its data folder: `state.json` in the old installation, and `credentials.json` in the new one. Both files also hold secrets, so do not share them.

## What comes over

- Workspaces, their titles, and whether they are archived. A custom section becomes In Progress.
- Open chats with their full history, subagents, to-dos, background tasks and read position.
- The provider's session ID. A chat resumes only on the PC, and under the OS account, that holds the provider's own session files.

An automatic effort becomes "no choice", which is what it meant. An old startup error is cleared, because it would block new messages.

## What stays in the old files

- Chats of providers that LeapMux dropped, and closed chats.
- Pane splits, terminals, file tabs, queued messages, and worktree clean-up records.
- Accounts, passwords, passkeys and tokens.

Keep the old files as the archive.
