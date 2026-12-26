# Vencord with the facet plugin built in, for Vesktop: vesktop.override { withSystemVencord = true; vencord = this; }.
{ vencord }:
vencord.overrideAttrs (old: {
  postPatch = (old.postPatch or "") + ''
    mkdir -p src/userplugins/facet
    cp ${../vencord}/{index,native,state}.ts src/userplugins/facet/
  '';

  doCheck = true;
  checkPhase = ''
    runHook preCheck
    pnpm exec tsc --noEmit
    node --test ${../vencord}/state.test.ts
    runHook postCheck
  '';
})
