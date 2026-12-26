/*
 * facet, a Vencord plugin that tells a Stream Deck about the call
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

import { app } from "electron";
import { renameSync, rmSync, writeFileSync } from "fs";
import { join } from "path";

// Only this user can read the folder, and it is empty after a logout. Without it there is no safe place for names.
const folder = process.env.XDG_RUNTIME_DIR;
const file = folder && join(folder, "facet-discord.json");

export function write(_: unknown, state: object) {
    if (!file) return;
    // facet drops the state of a process that is gone.
    writeFileSync(file + ".tmp", JSON.stringify({ ...state, pid: process.pid }), { mode: 0o600 });
    renameSync(file + ".tmp", file);
}

export function clear() {
    if (file) rmSync(file, { force: true });
}

app.on("will-quit", clear);
