# API explorer

A browsable rendering of [`boundary/openapi.yaml`](https://github.com/WisewareOrg/WiseKiosk/blob/main/boundary/openapi.yaml)
([ADR 0008 rev 9](decisions/0008-boundary-contract-openapi-codegen.md)), the whole wire contract —
routes, request and response shapes — built from [Swagger UI](https://github.com/swagger-api/swagger-ui)
([ADR 0029 rev 2](decisions/0029-api-explorer-swagger-ui.md)).

On this published site, "Try it out" is reference only; it is interactive locally with `just serve`
and `just docs-serve` running ([ADR 0029 rev 2](decisions/0029-api-explorer-swagger-ui.md)).

```{raw} html
<link rel="stylesheet" href="_static/swagger-ui/swagger-ui.css">
<div id="swagger-ui"></div>
<script src="_static/swagger-ui/swagger-ui-bundle.js"></script>
<script src="_static/swagger-ui/swagger-ui-standalone-preset.js"></script>
<script>
  window.addEventListener("DOMContentLoaded", function () {
    window.ui = SwaggerUIBundle({
      url: "_static/openapi.yaml",
      dom_id: "#swagger-ui",
      presets: [SwaggerUIBundle.presets.apis, SwaggerUIStandalonePreset],
      layout: "StandaloneLayout",
    });
  });
</script>
```
