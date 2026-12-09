import { defineConfig, type Plugin } from "vite";
import react from "@vitejs/plugin-react";
import path from "node:path";

const RUNTIME_EXTERNALS = [
  "react",
  "react-dom",
  "react/jsx-runtime",
  "@urmail/sdk",
  "@urmail/sdk/apps",
  "@urmail/hooks",
  "@urmail/ui",
  "@urmail/i18n",
] as const;

const RUNTIME_EXTERNAL_SET = new Set<string>(RUNTIME_EXTERNALS);

interface AstImportSpecifier {
  type: "ImportSpecifier" | "ImportDefaultSpecifier" | "ImportNamespaceSpecifier";
  local: { name: string };
  imported?: { type: string; name?: string; value?: unknown };
}

interface AstImportDeclaration {
  type: string;
  start: number;
  end: number;
  source?: { value?: unknown };
  specifiers?: AstImportSpecifier[];
}

/**
 * Rewrites external runtime ESM imports to read from `globalThis.__URMAIL_RUNTIME__["<id>"]`
 * so `dist/index.mjs` contains zero bare module specifiers when loaded via blob/HTTP ESM.
 */
function urmailRuntimeExternalsPlugin(): Plugin {
  return {
    name: "urmail-runtime-externals",
    renderChunk(code) {
      const ast = this.parse(code) as unknown as {
        body: AstImportDeclaration[];
      };

      const replacements: Array<{ start: number; end: number; text: string }> =
        [];

      for (const node of ast.body) {
        if (node.type !== "ImportDeclaration") continue;
        const sourceId =
          typeof node.source?.value === "string" ? node.source.value : "";
        if (!RUNTIME_EXTERNAL_SET.has(sourceId)) continue;

        const runtimeExpr = `globalThis.__URMAIL_RUNTIME__[${JSON.stringify(sourceId)}]`;
        const specifiers = node.specifiers ?? [];

        if (specifiers.length === 0) {
          replacements.push({
            start: node.start,
            end: node.end,
            text: `void ${runtimeExpr};`,
          });
          continue;
        }

        const statements: string[] = [];
        const namedBindings: string[] = [];

        for (const spec of specifiers) {
          if (spec.type === "ImportNamespaceSpecifier") {
            statements.push(`const ${spec.local.name} = ${runtimeExpr};`);
          } else if (spec.type === "ImportDefaultSpecifier") {
            statements.push(
              `const ${spec.local.name} = ${runtimeExpr}.default ?? ${runtimeExpr};`,
            );
          } else if (spec.type === "ImportSpecifier") {
            const importedName =
              spec.imported?.type === "Identifier"
                ? spec.imported.name
                : typeof spec.imported?.value === "string"
                  ? JSON.stringify(spec.imported.value)
                  : undefined;
            if (!importedName) continue;
            if (importedName === spec.local.name) {
              namedBindings.push(spec.local.name);
            } else {
              namedBindings.push(`${importedName}: ${spec.local.name}`);
            }
          }
        }

        if (namedBindings.length > 0) {
          statements.push(
            `const { ${namedBindings.join(", ")} } = ${runtimeExpr};`,
          );
        }

        replacements.push({
          start: node.start,
          end: node.end,
          text: statements.join("\n"),
        });
      }

      if (replacements.length === 0) {
        return null;
      }

      let result = code;
      for (let i = replacements.length - 1; i >= 0; i--) {
        const { start, end, text } = replacements[i];
        result = result.slice(0, start) + text + result.slice(end);
      }

      return { code: result, map: null };
    },
  };
}

export default defineConfig({
  plugins: [react(), urmailRuntimeExternalsPlugin()],
  build: {
    outDir: path.resolve(import.meta.dirname, "../dist"),
    emptyOutDir: false,
    sourcemap: false,
    lib: {
      entry: path.resolve(import.meta.dirname, "./src/plugin/index.tsx"),
      formats: ["es"],
      fileName: () => "index.mjs",
    },
    rollupOptions: {
      external: [...RUNTIME_EXTERNALS],
    },
  },
});
