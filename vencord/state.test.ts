import assert from "node:assert/strict";
import { test } from "node:test";

import { type Discord, summary } from "./state.ts";

const discord = (change: Partial<Discord> = {}): Discord => ({
    me: () => "me",
    voiceChannel: () => "general",
    channelName: id => id,
    userName: id => id,
    voices: () => ["me", "cy", "al", "bo"].map(userId => ({ userId, muted: userId === "al", video: userId === "me", stream: false, since: 1000 })),
    muted: () => true,
    deafened: () => false,
    calls: () => [],
    mentions: () => 2,
    ...change,
});

test("a call: the others by name, those who speak first, and the own switches", () => {
    assert.deepEqual(summary(discord(), new Set(["cy", "me", "gone"])), {
        mentions: 2, channel: "general", count: 4, muted: true, deafened: false, camera: true, sharing: false, since: 1000,
        people: [
            { name: "cy", speaking: true, muted: false },
            { name: "al", speaking: false, muted: true },
            { name: "bo", speaking: false, muted: false },
        ],
    });
});

test("two people keep their places when they speak", () => {
    const two = discord({ voices: () => ["al", "bo"].map(userId => ({ userId, muted: false, video: false, stream: false })) });
    assert.deepEqual((summary(two, new Set(["bo"])) as { people: { name: string; }[]; }).people.map(p => p.name), ["al", "bo"]);
});

test("no call: only who calls, and nothing of a call that rings for somebody else", () => {
    const calls = (ringing: string[]) => discord({ voiceChannel: () => undefined, calls: () => [{ channelId: "ann", ringing }] });
    assert.deepEqual(summary(calls(["me"]), new Set()), { mentions: 2, caller: "ann" });
    assert.deepEqual(summary(calls(["cy"]), new Set()), { mentions: 2 });
});

test("before the login there is nothing to tell", () => {
    assert.deepEqual(summary(discord({ me: () => undefined }), new Set()), { mentions: 2 });
});
