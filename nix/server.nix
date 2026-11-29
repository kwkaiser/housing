{ lib
, buildGoModule
, src
, version ? "dev"
}:

let
  depsKey = builtins.substring 0 16 (builtins.hashString "sha256"
    (builtins.readFile (src + "/go.mod") + builtins.readFile (src + "/go.sum")));
in
buildGoModule {
  pname = "housing";
  inherit version src;

  vendorHash = "sha256-GDGWVsPCwk67VFRmRfbM9hKA5p8PlM0WQy5o8FIMooM=";
  proxyVendor = true;
  overrideModAttrs = _: { name = "housing-go-modules-${depsKey}"; };

  subPackages = [ "cmd/housing" ];
  tags = [ "timetzdata" ];
  env.CGO_ENABLED = 0;
  env.GOEXPERIMENT = "jsonv2";

  ldflags = [
    "-s"
    "-w"
    "-X git.kwkaiser.io/kwkaiser/housing/internal/cli.version=${version}"
  ];

  doCheck = false;

  meta.mainProgram = "housing";
}
