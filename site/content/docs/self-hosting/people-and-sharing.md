---
title: "People and Sharing"
description: "Let people that you invite sign in to your LeapMux Hub with Google, share single chats with them, and end their access again."
type: docs
weight: 9
---

This page shows how to let people that you invite sign in with Google, and how to share single chats with them. The people that you invite are **guests**: they see only the chats that you share. Solo mode has one account and no sharing.

{{< callout type="warning" >}}
**A shared chat gives access to the machine.** A guest who can write to an agent can make it run commands and read files, with the operating system account that runs the Worker. The guest can also answer the approval prompts of the agent. So share a chat only when you would let this person use that account.

**The end of access does not undo anything.** It stops new access. What the agent did, and what the guest read or copied, stays.
{{< /callout >}}

## Before you share a chat

- **The account of the Worker is the real limit.** LeapMux shows a guest only the shared chats. But the agent can read each file of that account, and its `leapmux` command [reaches all your workspaces and Workers](/docs/security/trust-model/#what-an-agent-can-reach).
- **For a stronger limit, separate both accounts.** Run the shared chats on a Worker with its own operating system account, and register this Worker with its own LeapMux account. That account must be an administrator, because only an administrator can share chats.
- **Do not share a chat that runs on the machine of the Hub.** If the Worker uses the same operating system account as the Hub, the agent can read the `.env` file, the database, and `encryption.key`.
- **A guest sees the whole conversation,** also the part from before you shared it. Look for passwords and keys in it first.
- **Messages do not show who wrote them.** A message of a guest looks like one of yours.

## Set up sign-in with Google

You need a Hub with an address that starts with `https://`. See [Reverse Proxy](/docs/self-hosting/reverse-proxy/). For a test on your own computer, `http://localhost:4327` works too.

### 1. Create a client at Google

1. Open the [Google Cloud console](https://console.cloud.google.com/), and create an OAuth client of the type "Web application".
2. Add this redirect URI, with the address of your Hub:

   ```text
   https://hub.example.com/auth/idp/google/callback
   ```

3. Copy the client ID and the client secret.

If the Google project is in the state "Testing", Google can refuse people who are not on its list of test users. Add them there, or publish the app.

### 2. Write the .env file

The Hub reads the file `.env` in the folder of its config file. By default, this is `~/.config/leapmux/hub/.env` of the operating system account that runs the Hub. On Windows, it is `%APPDATA%\leapmux\hub\.env`.

On a new Hub, write this file before the first start. The Hub then creates the administrator itself, so no other person can take this place.

1. Create the file, and allow only this account to read it, because it holds a secret:

   ```bash
   mkdir -p ~/.config/leapmux/hub
   touch ~/.config/leapmux/hub/.env
   chmod 600 ~/.config/leapmux/hub/.env
   ```

2. Open the file in an editor, and add these lines with your own values:

   ```text
   LEAPMUX_HUB_ADMIN_EMAIL=you@example.com
   LEAPMUX_HUB_GOOGLE_CLIENT_ID=<client-id>
   LEAPMUX_HUB_GOOGLE_CLIENT_SECRET=<client-secret>
   LEAPMUX_HUB_PUBLIC_URL=https://hub.example.com
   ```

   `LEAPMUX_HUB_ADMIN_EMAIL` is the address of your Google account. Write the public address without a slash at the end.

3. If your Hub already has an administrator account without this email address, add the address to that account. Otherwise, the Hub creates a second administrator:

   ```bash
   leapmux admin user update <user> --email you@example.com --email-verified true
   ```

4. Restart the Hub:

   ```bash
   leapmux daemon hub restart
   ```

   On a new Hub, use `leapmux daemon hub start --startup=boot`.

5. Open the address of the Hub, and click **Sign In with Google**. You are signed in as an administrator.

With an administrator address in the file, the Hub turns on the setting `invited_people_only` at each start. Sign-up is then closed, and **every account that is not an administrator is a guest**. A guest cannot use Workers or workspaces of their own, so a person who needs them must be an administrator.

[Sign-in and sharing options](/docs/self-hosting/configuration-reference/#sign-in-and-sharing-options) lists each key and its rules.

### Keep a redirect URI that Google already knows

The word `google` in the redirect URI is the ID of the provider. If your Google client already has a URI with another ID, such as `https://hub.example.com/auth/idp/<id>/callback`, write that ID into the file:

```text
LEAPMUX_HUB_GOOGLE_PROVIDER_ID=<id>
```

Choose the ID before the first start with this file. A later change adds a second provider, and the first one stays until you [remove it](/docs/self-hosting/sign-in-providers/#remove-a-provider).

## Add a person

1. Open **Preferences → Administration → People & Sharing**. This page needs no **Unlock Administration…**.
2. Enter the email address of the person's Google account, and click **Add**. The page says that the person can sign in now, and shows the address of your Hub.
3. Send the person this address. LeapMux sends no invitation.

The person clicks **Sign In with Google**, and sees **Shared with Me** with the chats that you share. Until you share one, it says that nothing is shared with their email address yet.

## Share a chat

1. Open **Preferences → Administration → People & Sharing**.
2. Select the person under **People**.
3. Select the checkbox of each chat. LeapMux saves each change immediately. The chats that the person already has come first, under **Shared**.

You can also start from the chat: open the menu of its tab, and choose **Share…**. The page then shows only this chat, and **Shared** beside each person who has it.

- **Your own chats:** You can share only chats on your own Workers, and only with a person who is not an administrator.
- **Subagents:** A guest also sees the subagents of a shared chat.
- **Machines that are off:** A guest can use a chat only while its Worker is connected. Until then, the composer is closed and says why.

To stop sharing, clear the checkbox. The Hub then closes the connections of this person, and the app connects again with the chats that remain.

- **A closed chat** is no longer shared. To end access immediately, clear the checkbox before you close the chat.
- **An archived workspace** hides its shared chats from the guest and from this page. They are shared again when you unarchive the workspace. So clear the checkbox before you archive it, if the access must end.

## What a guest can do

| A guest can | A guest cannot |
| --- | --- |
| Read the whole shared chat | See other chats, workspaces, or the list of your Workers |
| Send messages and attach files | Schedule a message |
| Stop the agent, and change the message queue | Open, close, rename, or restart a chat |
| Answer questions and approval prompts | Change the model or the permission mode |
| | Open files, terminals, browser tabs, or Git |

This table lists what the app and the Worker allow the guest directly. The guest can still ask the agent to read a file or to run a Git command, and can send a slash command of the agent. An answer to an approval prompt can also allow more than one action, for example for the whole session.

## Remove a person

{{< callout type="warning" >}}
This deletes the account, together with every workspace and Worker that it owns.
{{< /callout >}}

1. Open **Preferences → Administration → People & Sharing**.
2. Click **Remove** beside the person, and click it again to confirm.

The Hub ends the sessions of this person and closes the connections. The sign-in page then says that the person was signed out. Messages that already wait in the queue of an agent stay there, so check the queue. If you add the person again, no chat is shared.

If you do not trust the person any more, also do this for each machine that ran a shared chat:

1. Check what the agent changed.
2. Replace the passwords, keys, and tokens that its account could read.
3. [Remove the machine](/docs/machines/workers/#remove-a-machine) from LeapMux, and register it again.
4. End your own sessions with [End Access](/docs/security/end-access/).

### Remove an administrator

The page cannot remove an administrator. To delete an address from the `.env` file is not enough either, because the account keeps its rights. Delete the address there first, and restart the Hub. Then run one of these commands:

```bash
leapmux admin user revoke-admin <user>
leapmux admin user delete <user> --force
```

After the first command, the person is a guest. The second one deletes the account.

## Bring over chats from an old installation

The tool `leapmux-import-legacy` copies the open chats of one old LeapMux version into a new, empty installation. You build it from the source code. Its README, `backend/cmd/leapmux-import-legacy/README.md`, names the version, and has the steps in the correct order and the list of what stays behind.

## If something goes wrong

### You cannot sign in with Google as the administrator

Give your account a password on the machine of the Hub, with the operating system account that runs the Hub:

```bash
leapmux recover reset-password <username>
```

If the Hub created your account, your username comes from the part of your address before the `@`. The Hub writes the usernames of all administrators to its [log](/docs/self-hosting/services/#check-status-and-logs) at each start, in the line `hub administrators`. On the sign-in page, click **Use a Password**, and enter the username and the new password. If your Hub has another database or data directory, see [Recover Access](/docs/self-hosting/recover/#select-the-hub).

### The page says "This account does not have access"

No account has the address of the Google account that the person chose. Compare the address with the one on **People & Sharing**, and add it. The person can click **Sign In with Google** again and choose another Google account.

### The Hub ignores the .env file

Look into the log of the Hub. At each start, it writes `loaded settings from <path>` or `no .env file at <path>`. The path depends on the account that runs the Hub, and on `--config`.

### "An account with this email exists but was never verified"

Somebody created an account with this address and did not prove that the address is theirs. The list shows it as **Unverified**. Delete that account with `leapmux admin user delete <user>`, and add the person again.

### A guest cannot recover the account by email

The link **Can't sign in?** sends no email to a guest, because a password would go around the sign-in with Google. The guest must sign in with Google.

## Related

- [Sign-in Providers](/docs/self-hosting/sign-in-providers/): GitHub, Apple, and company accounts, and what to do when Google shows an error about the redirect address.
- [Trust Model](/docs/security/trust-model/): what the Hub can see, and what an agent can reach.
- [Administer a Running Hub](/docs/self-hosting/admin-cli/): the commands for accounts and settings.
