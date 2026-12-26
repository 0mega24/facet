/*
 * facet, a Vencord plugin that tells a Stream Deck about the call
 * SPDX-License-Identifier: GPL-3.0-or-later
 */

import definePlugin, { PluginNative } from "@utils/types";
import {
    CallStore, ChannelStore, GuildReadStateStore, MediaEngineStore, RelationshipStore, SelectedChannelStore, UserStore, VoiceStateStore,
} from "@webpack/common";

import { type Discord, summary } from "./state";

const Native = VencordNative.pluginHelpers.facet as PluginNative<typeof import("./native")>;

const userName = (id: string) => {
    const user = UserStore.getUser(id);
    return RelationshipStore.getNickname(id) || user?.globalName || user?.username || "Somebody";
};

const discord: Discord = {
    me: () => UserStore.getCurrentUser()?.id,
    voiceChannel: () => SelectedChannelStore.getVoiceChannelId() ?? undefined,
    channelName(id) {
        const channel = ChannelStore.getChannel(id);
        return channel?.name || channel?.recipients?.map(userName).join(", ") || "a call";
    },
    userName,
    voices: channel => Object.values(VoiceStateStore.getVoiceStatesForChannel(channel)).map(v => ({
        userId: v.userId, muted: v.isVoiceMuted(), video: v.selfVideo, stream: !!v.selfStream, since: v.connectedAt,
    })),
    muted: () => MediaEngineStore.isSelfMute(),
    deafened: () => MediaEngineStore.isSelfDeaf(),
    calls: () => CallStore.getCalls(),
    mentions: () => GuildReadStateStore.getTotalMentionCount(),
};

const speaking = new Set<string>();
let timer: ReturnType<typeof setTimeout> | undefined;
let last = "";

// Many changes come together: one file for all of them.
const changed = () => {
    timer ??= setTimeout(() => {
        timer = undefined;
        const state = summary(discord, speaking);
        const text = JSON.stringify(state);
        if (text === last) return;
        last = text;
        Native.write(state);
    }, 100);
};
const stores = () => [CallStore, GuildReadStateStore, MediaEngineStore, SelectedChannelStore, UserStore, VoiceStateStore];

export default definePlugin({
    name: "facet",
    description: "Shows the call on a Stream Deck with facet: the channel, who speaks, mute, deafen, camera, and who calls",
    authors: [{ name: "0mega24", id: 0n }],
    enabledByDefault: true,

    flux: {
        SPEAKING({ userId, speakingFlags }: { userId: string; speakingFlags: number; }) {
            if (speakingFlags) speaking.add(userId);
            else speaking.delete(userId);
            changed();
        },
        VOICE_CHANNEL_SELECT() {
            speaking.clear();
        },
    },

    start() {
        for (const store of stores()) store.addChangeListener(changed);
        changed();
    },

    stop() {
        for (const store of stores()) store.removeChangeListener(changed);
        clearTimeout(timer);
        timer = undefined;
        last = "";
        Native.clear();
    },
});
