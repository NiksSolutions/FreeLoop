# Troubleshooting

Fixes for an app that won't open, an agent or provider that fails, a stuck session, and how to report a problem.

## The app won't open

{{FreeLoop releases aren't signed or notarized, so macOS blocks a downloaded copy the first time. Try to open it, then go to System Settings → Privacy & Security and choose **Open Anyway**. An app you built yourself opens normally.

The app needs a Mac with Apple Silicon and macOS 14 or later. After each update the Keychain asks again for access to the keys the app stored. That's expected: the signature changes with every build.|FreeLoop releases aren't signed, so Windows SmartScreen may stop a downloaded copy the first time. Choose **More info**, then **Run anyway**. An app you built yourself opens normally.

The app needs Windows 10 version 1809 or later with the Microsoft Edge WebView2 Runtime, which Windows 11 includes and the installer offers otherwise. Commands, hooks and the terminal run through Git Bash, from Git for Windows, which a fresh Windows does not have. The first-run guide and the new-session form then offer **Install Git for Windows**: FreeLoop downloads the official installer from GitHub, checks it, and installs Git for your account alone, without administrator rights. Git installed by hand from git-scm.com works the same. Either way FreeLoop finds it without a restart.|The app needs WebKitGTK and GTK from your distribution. If it won't start, run it from a terminal to see what is missing, and install your distribution's WebKitGTK package.

Keys go to the system keyring through the Secret Service, such as GNOME Keyring or KWallet, so one needs to be running to save a key.}}

## An agent won't start

Open Settings → Providers. Under **Agents you're signed in to**, each external agent shows **ready** or the reason it can't start.

- "Is not on your login PATH" means the agent's command isn't installed, or your login shell can't find it. Install it. For an agent that runs on Node.js, its card offers **Install Node.js** when your login PATH has none or one too old; or install Node.js yourself.
- An external agent signs in by itself, and FreeLoop never sees that sign-in. When a session says the agent isn't signed in, click **Sign in** there: it runs the agent's own sign-in in a terminal tab. Or run the agent once in a terminal and sign in there, for example `claude` for Claude Code.
- An agent preset you edited by hand refuses to start until you approve it in Settings → Permissions, under **Waiting for your approval**.

If a session's environment won't start, check it too:

- Docker needs Docker running, and a failing **Health check** blocks the session.
- SSH refuses a host key it doesn't know. Run `ssh` to the host once in a terminal and check the fingerprint.
- A sandboxed environment runs nothing if the sandbox can't be applied, and says why.

## A provider shows an error

In Settings → Providers, choose **Test connection** next to the provider. It shows **Connected** with the number of models, or the error the provider returned.

- Check the key, the address and the model name.
- For a local server such as Ollama or LM Studio, check that it's running.
- If **Local only** is on in Settings → Network, providers elsewhere are unreachable.

## A session is stuck

A session that isn't making progress shows a banner that starts with "Not getting on" and says why: an account limit was reached (and when it resets), the turn limit was reached, the same tool failed three times in a row, there were two rewinds in one turn, or two turns in a row ended in an error.

Use the banner's **Continue on** button, or the **Another profile…** menu, to carry on in a new session in the same project, with another profile such as one on a different provider or agent. The old session's last request and a summary of it go with it.

To carry on where you are instead, close the banner with its **×**. That also takes the session off Needs attention. The message stays in the conversation, and the banner comes back if the session gets stuck again.

> Continue on names the profile chosen for that agent under **When a session is stuck** on the profiles page. If an account limit was reached and the session's profile sets `onLimit`, the banner says it continues on that profile when the turn ends, and it does so without asking; closing the banner does not stop it.

## The sandbox's container won't start

An agent that runs its commands itself, such as Claude Code, has a Docker container as its sandbox.

- "The docker command is not installed" means what it says. Install Docker Desktop, OrbStack or Colima, and start the session again.
- The first start downloads the container's image. It needs the internet, and local-only mode off.
- An image of your own has to be built on Debian or Ubuntu. Node.js doesn't run on Alpine.
- "The sandbox was stopped" says what a program in it did, such as changing a file that git acts on. The change is undone, and your next message starts the sandbox again. A Docker environment says "the container was stopped" for the same. Another container of yours that changes the project's files can cause it too, as FreeLoop can't tell it from the agent's.
- "The sandbox's guard does not see what changes" means, on a Mac, that Docker shares your folders in an older way, in which read-only doesn't hold. Choose VirtioFS in the settings of Docker Desktop or Rancher Desktop. Colima needs a new machine for it: `colima delete`, then `colima start --vm-type vz --mount-type virtiofs`. That can delete your containers and images.

## The sandbox won't start on Linux

On Linux, the sandbox runs the built-in agent's commands under bubblewrap. Install the `bubblewrap` package if the session says it's missing.

Bubblewrap needs unprivileged user namespaces, and so does pasta, from the `passt` package, which gives sandboxed commands their network. Ubuntu 24.04 and later withhold them, through AppArmor, from programs that have no profile of their own, so the session says the sandbox would not start. To give bubblewrap a profile, save this as `/etc/apparmor.d/bwrap`:

```
abi <abi/4.0>,
include <tunables/global>

profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,
  include if exists <local/bwrap>
}
```

If pasta is installed, give it one too, saved as `/etc/apparmor.d/pasta`. Ubuntu's own profile for the package covers only `passt`, not `pasta`:

```
abi <abi/4.0>,
include <tunables/global>

profile pasta /usr/bin/pasta flags=(unconfined) {
  userns,
  include if exists <local/pasta>
}
```

Then load them with `sudo apparmor_parser -r /etc/apparmor.d/bwrap /etc/apparmor.d/pasta` (leave out the second without pasta) and start the session again.

> This lets every program that runs bubblewrap or pasta create user namespaces, as Flatpak does; Ubuntu restricts them to make some kernel attacks harder. If you would rather not, use a Docker environment to confine commands instead.

## Configuration problems and logs

If a settings file can't be read, a banner appears: "Configuration problems; using defaults where needed." Each line names the file, line and field. Fix it and save. FreeLoop picks up edits within a second, and the banner clears when the problem is gone. Items waiting for your approval aren't problems.

The app's log is {{`~/Library/Application Support/freeloop/logs/freeloop.log`|`%AppData%\freeloop\logs\freeloop.log`|`~/.config/freeloop/logs/freeloop.log`}}. It stays on your computer. In Settings → Data, **Show logs {{in the Finder|in File Explorer|in the file manager}}** opens the folder.

## Report a problem

In Settings → Data, under **Report a problem**, **Copy a report** puts a short diagnostic on your clipboard. **Show what is copied** displays it first.

![Report a problem, in Settings → Data](report)

The report holds FreeLoop's version, this computer's system version, model, chip and memory, the agent, provider, model, mode and status of the open session (or the session last open), how far the counts kept from your transcripts are behind them, where the app's own work stands (its goroutines, by the calls they are in, without any values), and the log's last 200 lines. It leaves out your conversation, your files, session titles and your keys. Secrets the app knows are removed, and your home folder's path is written as `~`.

> Log lines can still name your projects, so read the report before you share it.

Nothing is sent anywhere. Paste the report into an issue on the project's GitHub page yourself. For a security problem, use a private security advisory there instead of a public issue.
