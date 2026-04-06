# Changelog

Todos los cambios relevantes de este proyecto se documentan en este archivo.

## [v0.1.0] - 2026-04-06

### Added

- CLI base con comandos `add`, `del`, `rename`, `list` y resolucion por nombre (`pj <name>`).
- Soporte para agregar uno o multiples paths: `pj add <p1> <p2> ...`.
- Soporte para alta masiva por directorio base: `pj add -a <base ...>`.
- TUI interactiva con filtro dinamico, colores y columnas de metadata.
- Columna de tamano humano por proyecto (`SIZE`) y limpieza de `.venv`, `venv`, `node_modules`, `.cache`.
- Orden por columna (clic/F1..F6), inversion de orden y orden por recencia.
- Mostrar rutas del home en formato compacto (`~/...`) en listados y TUI.
- Completion para `pj` y alias `pg` con autocompletado de nombres.
- Optimizacion cache-first: inicio rapido con cache y refresco asincrono en segundo plano.
- Comando `pj names --cached` para completion de baja latencia.

### Changed

- `pj list` ahora usa cache por defecto y agrega `--refresh` para recalc completo bajo demanda.
- `pj <name>` abre shell en modo interactivo; `--path` fuerza salida de ruta para scripting.
- Mensajes de CLI normalizados a espanol neutro.

### Fixed

- Prevencion de duplicados por rutas equivalentes via symlink (`filepath.EvalSymlinks`).
- Reduccion de bloqueos/esperas en DB para flujos de lectura paralela.
