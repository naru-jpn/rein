# Quick start

Inspect an app, navigate to another screen, and capture the result from a terminal.
Use a test device. The steps below open Settings without changing any preferences.

## Choose a device

Follow the [setup guide](setup.md) for your platform. Run these commands in a shell
where `rein` is on your `PATH`.

```sh
rein doctor
rein devices
```

A successful diagnosis means the host is ready. You still need a booted emulator,
simulator or connected device. If several appear, select one using its serial or UDID.

```sh
export REIN_DEVICE=emulator-5554
```

Replace the example with a value from the `SERIAL` column. Run `unset REIN_DEVICE`
to return to automatic selection.

## Open Settings

On Android, launch the Settings package. The first operation may install the agent.

```sh
rein launch com.android.settings
```

On iOS, use the Settings bundle ID instead. Starting the test runner can take a minute or two.

```sh
rein launch com.apple.Preferences
```

## Read the screen and choose a row

```sh
rein elements
```

Look for a navigation row, such as **Apps** on Android or **General** on iOS.
The last column contains a selector. Copy it exactly and wrap it in shell quotes.
Labels depend on the OS, vendor and device language. Avoid rows that toggle a setting.

For example, if the row exposes `text="Apps"`, run the following.

```sh
rein -after elements tap 'text="Apps"'
```

The output should now describe the destination page. If the screen keeps changing,
rein prints the last sample and a warning. For a specific result, wait for a known
label with `rein wait 'text=…'`. See [Choosing a wait](reference.md#choosing-a-wait).

## Capture the result and return

```sh
rein screenshot -annotate -o settings.png
rein key back
rein agent stop
```

Open `settings.png` to compare the numbered boxes with the element list.
The agent normally stays running between CLI calls. Stopping it releases the session.

## Next steps

- Run `rein help tap` or browse the [CLI reference](cli.md).
- [Connect an AI agent](mcp.md) and ask it to describe the screen.
- [Automate the same steps over HTTP](http-api.md) or [use Go](../README.md#go-library).
