{
  lib,
  buildGo126Module,
  copyDesktopItems,
  makeDesktopItem,
  pkg-config,
  wrapGAppsHook3,
  gtk3,
  webkitgtk_4_1,
  glib-networking,
  gitMinimal,
  openssh,
}:
let
  root = ../..;
in
buildGo126Module {
  pname = "baseline-manager";
  version = "0-unstable";

  src = lib.fileset.toSource {
    inherit root;
    fileset = lib.fileset.unions [
      ../app.go
      ../app_test.go
      ../console_app.go
      ../main.go
      ../go.mod
      ../go.sum
      ../internal
      ../frontend
      ./baseline-manager.svg
      (root + "/scenes/BASELINE.scn") # read by the tests
    ];
  };
  modRoot = "app";

  # After changing go.mod, set this to lib.fakeHash, build, and paste in the
  # hash Nix reports.
  vendorHash = "sha256-y+hhovS1wVZkSXig8LOpjlek20O9VErVYmw+VGLfIfI=";

  # Same tags as the Makefile.
  tags = [
    "desktop"
    "production"
    "webkit2_41"
  ];
  ldflags = [
    "-s"
    "-w"
  ];

  nativeBuildInputs = [
    copyDesktopItems
    pkg-config
    wrapGAppsHook3
  ];
  buildInputs = [
    gtk3
    webkitgtk_4_1
    glib-networking
  ];

  nativeCheckInputs = [ gitMinimal ];
  # Compares against this repo's real git history, which isn't in the sandbox.
  checkFlags = [ "-skip=^TestBatchMatchesSingleCalls$" ];

  desktopItems = [
    (makeDesktopItem {
      name = "baseline-manager";
      desktopName = "Baseline Manager";
      comment = "Back up, compare and roll back the X32 baseline and presets";
      exec = "baseline-manager";
      icon = "baseline-manager";
      categories = [
        "AudioVideo"
        "Audio"
      ];
      startupWMClass = "baseline-manager";
    })
  ];

  postInstall = ''
    mv $out/bin/baselinemgr $out/bin/baseline-manager
    install -Dm644 packaging/baseline-manager.svg \
      $out/share/icons/hicolor/scalable/apps/baseline-manager.svg
  '';

  # Added at the end of PATH, so the computer's own git and its saved GitHub
  # login are used when there is one.
  preFixup = ''
    gappsWrapperArgs+=(--suffix PATH : ${
      lib.makeBinPath [
        gitMinimal
        openssh
      ]
    })
  '';

  meta = {
    description = "Back up, compare and roll back the X32 baseline and presets";
    mainProgram = "baseline-manager";
    platforms = lib.platforms.linux;
  };
}
