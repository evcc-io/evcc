import type { Eebus } from "@/types/evcc";

function sortedEntries(obj: object): [string, unknown][] {
  const firstKeys = ["id", "name", "type", "template"];
  return Object.entries(obj).sort(([a], [b]) => {
    const ai = firstKeys.indexOf(a);
    const bi = firstKeys.indexOf(b);
    if (ai >= 0 || bi >= 0) {
      return (ai >= 0 ? ai : Infinity) - (bi >= 0 ? bi : Infinity);
    }
    return a.localeCompare(b);
  });
}

// recursively reorder keys so priority keys (e.g. template) stay first at every nesting level
function sortedDeep(value: unknown): unknown {
  if (Array.isArray(value)) {
    return value.map(sortedDeep);
  }
  if (value && typeof value === "object") {
    return Object.fromEntries(sortedEntries(value).map(([k, v]) => [k, sortedDeep(v)]));
  }
  return value;
}

export function formatJson(obj: unknown, expandKeys: string[] = []): string {
  if (!obj || typeof obj !== "object") {
    return JSON.stringify(obj, null, 2);
  }

  const lines: string[] = [];

  for (const [key, value] of sortedEntries(obj)) {
    let valueStr: string;

    // Check if this key should be expanded (only if not empty)
    if (
      expandKeys.includes(key) &&
      (Array.isArray(value) || (typeof value === "object" && value !== null))
    ) {
      if (Array.isArray(value)) {
        if (value.length === 0) {
          // Keep empty arrays compact
          valueStr = "[]";
        } else {
          const arrayItems = value.map((item) => {
            const itemStr = JSON.stringify(sortedDeep(item));
            return `    ${itemStr.replace(/\\n/g, "\n")}`;
          });
          valueStr = `[\n${arrayItems.join(",\n")}\n  ]`;
        }
      } else {
        // Object expansion
        const objEntries = sortedEntries(value);
        if (objEntries.length === 0) {
          // Keep empty objects compact
          valueStr = "{}";
        } else {
          const objItems = objEntries.map(([k, v]) => {
            const itemStr = JSON.stringify(sortedDeep(v));
            return `    ${JSON.stringify(k)}: ${itemStr.replace(/\\n/g, "\n")}`;
          });
          valueStr = `{\n${objItems.join(",\n")}\n  }`;
        }
      }
    } else {
      // Single line for everything else
      valueStr = JSON.stringify(sortedDeep(value)).replace(/\\n/g, "\n");
    }

    lines.push(`  ${JSON.stringify(key)}: ${valueStr}`);
  }

  return `{\n${lines.join(",\n")}\n}`;
}

const shorten = (id: string) => `***${id.slice(-4)}`;

export function redactEebus({ config, status, ...rest }: Eebus): Eebus {
  return {
    ...rest,
    config: config && {
      ...config,
      shipid: shorten(config.shipid),
      certificate: config.certificate && { ...config.certificate, public: "***" },
    },
    status: status && { ...status, ski: shorten(status.ski), qr: status.qr && "***" },
  };
}
