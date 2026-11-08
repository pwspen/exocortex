# internal

Private Go implementation packages. The root command calls app; reusable packages sit below it.
Dependencies point from orchestration to standalone packages. Standalone packages never import app.
Keep tests beside the package they exercise and expose only the API another package needs.
