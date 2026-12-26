/*
 * facet, a Vencord plugin that tells a Stream Deck about the call
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

// What the plugin asks Discord. Plain functions, so that the test needs no Discord.
export interface Discord {
    me(): string | undefined;
    voiceChannel(): string | undefined;
    channelName(id: string): string;
    userName(id: string): string;
    voices(channel: string): { userId: string; muted: boolean; video: boolean; stream: boolean; since?: number | null; }[];
    muted(): boolean;
    deafened(): boolean;
    calls(): { channelId: string; ringing: string[]; }[];
    mentions(): number;
}

/** The state for facet. Without a call it has only what counts then: who calls, and the mentions. */
export function summary(discord: Discord, speaking: Set<string>) {
    const me = discord.me();
    const channel = discord.voiceChannel();
    const call = me && discord.calls().find(c => c.channelId !== channel && c.ringing.includes(me));
    const always = {
        mentions: discord.mentions(),
        ...call && { caller: discord.channelName(call.channelId) },
    };
    if (!me || !channel) return always;

    const voices = discord.voices(channel);
    const mine = voices.find(v => v.userId === me);
    const people = voices
        .filter(v => v.userId !== me)
        .map(v => ({ name: discord.userName(v.userId), speaking: speaking.has(v.userId), muted: v.muted }))
        .sort((a, b) => a.name.localeCompare(b.name));
    // The deck has room for two: with more, those who speak come first.
    if (people.length > 2) people.sort((a, b) => Number(b.speaking) - Number(a.speaking));
    return {
        ...always,
        channel: discord.channelName(channel),
        count: voices.length,
        people,
        muted: discord.muted(),
        deafened: discord.deafened(),
        camera: mine?.video ?? false,
        sharing: mine?.stream ?? false,
        ...mine?.since && { since: Math.floor(mine.since) },
    };
}
