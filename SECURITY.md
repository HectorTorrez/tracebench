# Security

## Report a vulnerability

Report it privately: in this repository on GitHub, open **Security**, then **Report a vulnerability**. Please don't open a public issue. Say how to reproduce it and what someone could do with it.

Fixes go into the latest release. Older ones aren't maintained.

## What to know before using it

- **Without accounts there is no sign-in.** The server listens on 127.0.0.1 for that reason. Whoever reaches its port can read every trace, change projects and run your model. Don't publish it on a network; set up accounts first, as the README explains.
- **Traces hold what your users wrote.** Messages, prompts and tool results are stored as plain text in the SQLite file. Only saved API and agent keys are encrypted.
- **The key file belongs with the database.** `tracebench.db.key` decrypts the saved keys. Keep both files private and out of git, and back them up together.
- **What leaves your machine:** requests to the model provider when you use a real model, requests to your own agent when you set its URL, and GitHub for signing in when you set up accounts.
- **`tracebench connect` lets a server use your plan.** While it is open, that server can send prompts to your Claude Code or Codex and read the answers. It can't get your sign-in, and the models have no tools to read or change your computer. Connect only to servers you trust. The key is kept in your user's configuration folder; **Disconnect** in Account cancels it.
- **A project file decides where `AGENT_KEY` goes.** `tracebench test` sends it to the `agentUrl` in the file, or in `--agent-url`. In CI, don't give secrets to runs of changes you haven't reviewed.
