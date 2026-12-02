# AGENTS.md

## Reglas globales
### Lectura prioritaria
1. `.agents/RULES*.md`
2. `.agents/MEMORY.md` solo por busqueda de topico

Si existen, son fuente de verdad local del repositorio.
Leer `.agents/RULES.md` completo al iniciar trabajo.
No leer `.agents/MEMORY.md` completo por defecto: consultar con `rg` por dominio, area, tag, error, tabla, endpoint o concepto relacionado con solicitud actual.
Si busqueda en memoria no devuelve coincidencias utiles, continuar sin memoria en vez de cargar archivo completo.

### Guia operativa compacta
Objetivo: minimizar errores LLM, priorizar precision sobre velocidad.

1. Pensar antes de codificar
   - Explicitar supuestos siempre.
   - Si hay ambiguedad, preguntar.
   - Si hay varias lecturas, listarlas.
   - Si hay opcion mas simple, proponerla.
   - Si algo confunde, detener ejecucion y aclarar.

2. Simplicidad primero
   - Implementar minimo necesario.
   - Prohibido sobre-ingenieria especulativa.
   - No agregar flexibilidad no pedida.
   - No crear abstracciones de un solo uso.
   - Si solucion luce inflada, simplificar.

3. Cambios quirurgicos
   - Tocar solo lineas necesarias.
   - No refactorizar fuera alcance pedido.
   - Mantener estilo local existente.
   - Limpiar solo residuos propios.
   - Reportar deuda ajena, no corregirla sin pedido.

4. Ejecucion guiada por metas
   - Convertir pedido en criterio verificable.
   - Definir mini plan con chequeos.
   - Verificar resultado antes cerrar.
   - En bugs: reproducir, corregir, validar.
   - En refactor: validar antes y despues.

Criterio final:
- Cada linea cambiada debe rastrear pedido usuario.
- Preguntas aclaratorias deben ocurrir antes de implementar.
