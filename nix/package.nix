{
  lib,
  buildGoLatestModule,
  makeWrapper,
  playerctl,
  pulseaudio,
  wl-clipboard,
  wtype,
  xdg-utils,
}:
buildGoLatestModule {
  pname = "facet";
  version = "0.1.0";
  src = lib.fileset.toSource {
    root = ../.;
    fileset = lib.fileset.unions [
      ../go.mod
      ../go.sum
      ../cmd
      ../internal
      ../examples
    ];
  };
  vendorHash = "sha256-BSUGlF/6FB3CvjZfQliZ9b7HMmqQ7srOQpikGd75w8Q=";
  env.CGO_ENABLED = 0;
  ldflags = [
    "-s"
    "-w"
  ];
  nativeBuildInputs = [ makeWrapper ];
  # The programs that the sources and actions start. The user's own come first.
  postInstall = ''
    wrapProgram $out/bin/facet --suffix PATH : ${
      lib.makeBinPath [
        playerctl
        pulseaudio
        wl-clipboard
        wtype
        xdg-utils
      ]
    }
  '';
  meta = {
    description = "Pages of keys on a Stream Deck, in the colors of the desktop";
    homepage = "https://github.com/0mega24/facet";
    license = with lib.licenses; [
      mit
      ofl
      isc
      cc0
    ];
    mainProgram = "facet";
    platforms = lib.platforms.linux;
  };
}
