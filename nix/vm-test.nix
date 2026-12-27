# facet as a user runs it, on a fake deck that the kernel shows as a USB device, with real sound and a real player.
{ pkgs, facet }:
let
  song =
    pkgs.runCommand "song.ogg"
      {
        nativeBuildInputs = [ pkgs.ffmpeg-headless ];
      }
      ''
        ffmpeg -f lavfi -i "aevalsrc=0.2*sin(2*PI*90*t)*abs(sin(3*t))+0.1*sin(2*PI*1000*t)*abs(sin(2*t)):d=600" -metadata title="A Long Song" -metadata artist="The Testers" -c:a libvorbis song.ogg
        mv song.ogg $out
      '';
in
pkgs.testers.runNixOSTest {
  name = "facet-deck";
  nodes.machine = {
    imports = [ ./nixos-module.nix ];
    boot.kernelModules = [ "uhid" ];
    services.pipewire = {
      enable = true;
      pulse.enable = true;
      alsa.enable = true;
    };
    users.users.me = {
      isNormalUser = true;
      uid = 1000;
    };
    # A login at the seat: the udev rule gives the deck to that user only.
    services.getty.autologinUser = "me";
    environment.systemPackages = [
      facet
      pkgs.pulseaudio
      pkgs.playerctl
      (pkgs.mpv.override { scripts = [ pkgs.mpvScripts.mpris ]; })
    ];
    virtualisation.memorySize = 1536;
  };
  testScript = ''
    import json
    import shlex
    import time

    HOME, MIC, LAST = 0, 5, 10


    def fake(command):
        answer = machine.succeed(f"echo {shlex.quote(command)} | ${pkgs.socat}/bin/socat -t 5 - UNIX-CONNECT:/run/fakedeck.sock").strip()
        assert not answer.startswith("error"), answer
        return answer


    def user(command):
        return machine.succeed(f"su me -c {shlex.quote('export XDG_RUNTIME_DIR=/run/user/1000; ' + command)}")


    def until(what, check):
        end = time.monotonic() + 20
        while not check():
            assert time.monotonic() < end, what
            time.sleep(0.1)


    def ask(do):
        return json.loads(user(f"echo '{json.dumps({'do': do})}' | ${pkgs.socat}/bin/socat -t 5 - UNIX-CONNECT:/run/user/1000/facet.sock"))


    def page(name):
        until(f"page {name}", lambda: ask("status")["page"] == name)


    def shot(name):
        time.sleep(0.5)
        fake(f"save /tmp/{name}.png")
        machine.copy_from_machine(f"/tmp/{name}.png", "")


    def values():
        return ask("values")["values"]


    machine.wait_for_unit("multi-user.target")
    machine.wait_for_file("/run/user/1000/pipewire-0")
    machine.succeed("systemd-run --unit fakedeck ${facet}/bin/fakedeck")
    machine.wait_for_file("/run/fakedeck.sock")
    NODE = "/sys/bus/hid/devices/*0FD9*/hidraw/hidraw*"  # QEMU has a hidraw device too
    machine.wait_until_succeeds(f"ls -d {NODE}")

    with subtest("only the user at the screen may open the deck"):
        machine.succeed(f"udevadm settle; getfacl -p /dev/$(basename {NODE}) | grep user:me:rw")

    user("pactl load-module module-null-sink media.class=Audio/Sink sink_name=desk sink_properties=device.description=Desk")
    user("pactl load-module module-null-sink media.class=Audio/Source/Virtual sink_name=mic channel_map=mono")
    user("pactl set-default-sink desk; pactl set-default-source mic; pactl set-sink-volume desk 10%")
    user("systemd-run --user --unit player mpv --no-video --loop ${song}")
    user("systemd-run --user --unit facet facet")
    until("the light is on", lambda: json.loads(fake("state"))["Brightness"] == 70)
    page("home")
    until("all sources", lambda: values().get("audio", {}).get("mic") and values().get("media", {}).get("title") and "cpu" in values().get("system", {}))
    shot("home")

    with subtest("the mic key mutes the real mic"):
        fake(f"tap {MIC}")
        until("the mic is off", lambda: "yes" in user("pactl get-source-mute @DEFAULT_SOURCE@"))
        until("facet knows", lambda: values()["audio"]["mic_muted"])
        shot("muted")
        fake(f"tap {MIC}")
        until("the mic is on", lambda: "no" in user("pactl get-source-mute @DEFAULT_SOURCE@"))
        fake(f"hold {MIC} 800")
        until("all sound is off", lambda: "yes" in user("pactl get-sink-mute @DEFAULT_SINK@"))
        assert "no" in user("pactl get-source-mute @DEFAULT_SOURCE@"), "the hold muted the mic too"
        fake(f"hold {MIC} 800")
        until("the sound is on", lambda: "no" in user("pactl get-sink-mute @DEFAULT_SINK@"))

    with subtest("media"):
        fake("tap 2")
        page("media")
        until("it plays", lambda: values()["other"].get("playing"))
        until("facet hears it", lambda: "11025Hz" in user("pactl list short source-outputs"))
        assert not values()["audio"]["listener"], "facet counts as an app that hears the mic"
        for i in range(4):
            shot(f"media{i}")
        fake("tap 7")
        until("it pauses", lambda: "Paused" in user("playerctl status"))
        until("facet knows", lambda: not values()["other"]["playing"])
        until("facet stops to listen", lambda: "11025Hz" not in user("pactl list short source-outputs"))
        before = float(user("playerctl position"))
        fake("tap 8")
        until("10 seconds on", lambda: float(user("playerctl position")) >= before + 9)
        fake(f"tap {HOME}")

    with subtest("sound"):
        fake("tap 3")
        page("sound")
        user("pactl set-sink-volume @DEFAULT_SINK@ 50%")
        until("facet hears of it", lambda: values()["audio"]["level"] == 50)
        fake("tap 2")
        until("49 %", lambda: "49%" in user("pactl get-sink-volume @DEFAULT_SINK@"))
        fake("hold 4 1000")
        time.sleep(0.5)
        level = values()["audio"]["level"]
        assert 55 <= level <= 90, f"up from 49 % for a second ends at {level}"
        shot("sound")
        fake("tap 14")
        page("per-app")
        fake("tap 6")  # the lower half of the fader
        until("the player is quieter", lambda: values()["audio"]["apps"][0]["level"] == 95)
        shot("per-app")
        fake(f"tap {HOME}")

    for key, name in {1: "music", 6: "talk", 7: "stream", 8: "games", 11: "system"}.items():
        page("home")
        fake(f"tap {key}")
        page(name)
        shot(name)
        fake(f"tap {HOME}")

    with subtest("a guest on home"):
        page("home")
        user("facet put build --value 62% --label build --for 1m")
        shot("guest")

    with subtest("facet try walks through a page"):
        user("touch /tmp/answers /tmp/try.out; systemd-run --user --unit try sh -c 'tail -f /tmp/answers | facet try -o /tmp/try.md media > /tmp/try.out'")
        for n, (key, answer) in enumerate([(HOME, ""), (MIC, ""), (6, "n it stays"), (7, ""), (8, "s"), (9, "q")], 1):
            # The Enter of a person is the line break, so there is none here.
            until(f"key {n} is lit", lambda: machine.succeed("cat /tmp/try.out").count("... did it work?") == n - 1 and machine.succeed("cat /tmp/try.out").split("work?")[-1].strip())
            time.sleep(0.3)
            if n == 2:
                shot("try")
                fake("tap 7")  # not the lit key: nothing happens
                time.sleep(0.3)
                assert machine.succeed("cat /tmp/try.out").count("... did it work?") == 1
            fake(f"tap {key}")
            until(f"key {n} was pressed", lambda: machine.succeed("cat /tmp/try.out").count("... did it work?") == n)
            user(f"echo '{answer}' >> /tmp/answers")
        machine.wait_for_file("/tmp/try.md")
        report = machine.succeed("cat /tmp/try.md")
        print(report)
        assert report.count("- works") == 3 and "- fails: 10 s (it stays)" in report, report
        page("home")

    with subtest("a deck that is unplugged comes back"):
        machine.succeed("systemctl stop fakedeck")
        machine.wait_until_fails(f"ls -d {NODE}")
        machine.succeed("systemd-run --unit fakedeck2 ${facet}/bin/fakedeck")
        machine.wait_until_succeeds(f"ls -d {NODE}")
        until("the pictures are back", lambda: json.loads(fake("state"))["Pictures"] >= 15)
        fake("tap 1")
        page("music")

    state = json.loads(fake("state"))
    assert "Fault" not in state, state
    print(user("ps -o rss=,time= -C .facet-wrapped"))
    # The boot logo again, and no child left behind.
    user("systemctl --user stop facet")
    machine.fail("pgrep -f 'pactl subscribe'")
  '';
}
