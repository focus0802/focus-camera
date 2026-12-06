import tseslint from "typescript-eslint";

const GENERIC_PRIVATE_IPV4_ALLOWLIST = new Set([
  "192.168.1.1",
  "192.168.1.100",
  "192.168.0.1",
]);

const PRIVATE_IPV4_RE =
  /(?:^|[^0-9.])((?:10\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])|192\.168)\.\d{1,3}\.\d{1,3})(?:[^0-9.]|$)/g;

const SECRET_PATTERNS = [
  /ghp_[A-Za-z0-9]{20,}/,
  /gho_[A-Za-z0-9]{20,}/,
  /github_pat_[A-Za-z0-9_]{20,}/,
  /\bsk-[A-Za-z0-9]{20,}/,
  /\bAKIA[0-9A-Z]{16}\b/,
  /\bAIza[0-9A-Za-z_-]{35}\b/,
  /-----BEGIN [A-Z ]*PRIVATE KEY-----/,
];

function checkStringForSecretsOrStudioIPs(context, node, text) {
  if (typeof text !== "string" || !text) return;
  PRIVATE_IPV4_RE.lastIndex = 0;
  let match;
  while ((match = PRIVATE_IPV4_RE.exec(text)) !== null) {
    const ip = match[1];
    if (!GENERIC_PRIVATE_IPV4_ALLOWLIST.has(ip)) {
      context.report({
        node,
        message: `Do not hardcode non-generic studio IP "${ip}" in tracked source. Load from /api/cameras or use generic examples (192.168.1.1, 192.168.1.100).`,
      });
    }
  }
  for (const re of SECRET_PATTERNS) {
    if (re.test(text)) {
      context.report({
        node,
        message:
          "Potential hardcoded token or private key detected. Never commit credentials in this public repository.",
      });
      break;
    }
  }
}

function getJSXAttr(openingElement, attrName) {
  return openingElement.attributes.find(
    (attr) => attr.type === "JSXAttribute" && attr.name?.name === attrName
  );
}

function exprContainsText(node, needle) {
  if (!node) return false;
  if (node.type === "Literal") {
    return typeof node.value === "string" && node.value.includes(needle);
  }
  if (node.type === "JSXExpressionContainer") {
    return exprContainsText(node.expression, needle);
  }
  if (node.type === "TemplateLiteral") {
    return node.quasis.some((q) => (q.value.raw || "").includes(needle));
  }
  if (node.type === "BinaryExpression") {
    return (
      exprContainsText(node.left, needle) || exprContainsText(node.right, needle)
    );
  }
  return false;
}

const focusPlugin = {
  rules: {
    "no-native-dialogs": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Disallow window.alert(), window.confirm(), and window.prompt() in desktop WebViews.",
        },
        schema: [],
      },
      create(context) {
        const DIALOG_FNS = new Set(["alert", "confirm", "prompt"]);
        const GLOBAL_HOSTS = new Set(["window", "globalThis", "self"]);
        return {
          CallExpression(node) {
            const callee = node.callee;
            if (callee.type === "Identifier" && DIALOG_FNS.has(callee.name)) {
              context.report({
                node,
                message: `Never call ${callee.name}(). Use Dialog (@/components/arc/dialog) for confirmations or Alert (@/components/arc/alert) for status notices.`,
              });
              return;
            }
            if (
              callee.type === "MemberExpression" &&
              !callee.computed &&
              callee.object.type === "Identifier" &&
              GLOBAL_HOSTS.has(callee.object.name) &&
              callee.property.type === "Identifier" &&
              DIALOG_FNS.has(callee.property.name)
            ) {
              context.report({
                node,
                message: `Never call ${callee.object.name}.${callee.property.name}(). Use Dialog (@/components/arc/dialog) for confirmations or Alert (@/components/arc/alert) for status notices.`,
              });
            }
          },
        };
      },
    },

    "no-raw-html-controls": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Prefer @uiarc components in src/components/arc/ instead of raw <select> or <input> elements.",
        },
        schema: [],
      },
      create(context) {
        return {
          JSXOpeningElement(node) {
            if (node.name.type !== "JSXIdentifier") return;
            const tag = node.name.name;
            if (tag === "select") {
              context.report({
                node,
                message:
                  "Do not use raw <select>. Use MorphSelect (@/components/arc/morph-select/morph-select) or SegmentedControl (@/components/arc/segmented-control/segmented-control).",
              });
            } else if (tag === "input") {
              context.report({
                node,
                message:
                  "Do not use raw <input>. Use the matching @uiarc control in @/components/arc/ (Input, NumberField, SearchField, PasswordField, TimePicker, DatePicker, Checkbox, Switch).",
              });
            }
          },
        };
      },
    },

    "no-anchor-download": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Disallow <a download> exports in WKWebView / WebView2; use POST /api/recordings/export.",
        },
        schema: [],
      },
      create(context) {
        return {
          JSXOpeningElement(node) {
            if (
              node.name.type === "JSXIdentifier" &&
              node.name.name === "a" &&
              getJSXAttr(node, "download")
            ) {
              context.report({
                node,
                message:
                  "Never use <a download> in desktop WebViews; call POST /api/recordings/export to trigger the native save dialog.",
              });
            }
          },
          AssignmentExpression(node) {
            if (
              node.left.type === "MemberExpression" &&
              !node.left.computed &&
              node.left.property.type === "Identifier" &&
              node.left.property.name === "download"
            ) {
              context.report({
                node,
                message:
                  "Never assign element.download in desktop WebViews; call POST /api/recordings/export to trigger the native save dialog.",
              });
            }
          },
          CallExpression(node) {
            const callee = node.callee;
            if (
              callee.type === "MemberExpression" &&
              !callee.computed &&
              callee.property.type === "Identifier" &&
              callee.property.name === "setAttribute" &&
              node.arguments.length >= 1 &&
              node.arguments[0].type === "Literal" &&
              node.arguments[0].value === "download"
            ) {
              context.report({
                node,
                message:
                  "Never set download attribute on links in desktop WebViews; call POST /api/recordings/export.",
              });
            }
          },
        };
      },
    },

    "no-hardcoded-secrets-or-studio-ips": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Disallow hardcoded credentials, tokens, or non-generic private studio IPs in frontend source.",
        },
        schema: [],
      },
      create(context) {
        return {
          Literal(node) {
            if (typeof node.value === "string") {
              checkStringForSecretsOrStudioIPs(context, node, node.value);
            }
          },
          TemplateElement(node) {
            checkStringForSecretsOrStudioIPs(
              context,
              node,
              node.value?.cooked ?? node.value?.raw ?? ""
            );
          },
        };
      },
    },

    "top-header-three-columns": {
      meta: {
        type: "problem",
        docs: {
          description:
            "Keep .top-header as a 3-column draggable header (.brand-area, .main-nav, .header-actions) so Tabs stay centered.",
        },
        schema: [],
      },
      create(context) {
        return {
          JSXElement(node) {
            const opening = node.openingElement;
            if (
              opening.name.type !== "JSXIdentifier" ||
              opening.name.name !== "header"
            ) {
              return;
            }
            const classAttr = getJSXAttr(opening, "className");
            if (!classAttr || !exprContainsText(classAttr.value, "top-header")) {
              return;
            }

            const onMouseDownAttr = getJSXAttr(opening, "onMouseDown");
            if (
              !onMouseDownAttr ||
              onMouseDownAttr.value?.type !== "JSXExpressionContainer" ||
              onMouseDownAttr.value.expression.type !== "Identifier" ||
              onMouseDownAttr.value.expression.name !== "handleHeaderMouseDown"
            ) {
              context.report({
                node: opening,
                message:
                  ".top-header must keep onMouseDown={handleHeaderMouseDown} so desktop window dragging continues working.",
              });
            }

            const directChildren = node.children.filter((child) => {
              if (child.type === "JSXText") {
                return child.value.trim().length > 0;
              }
              if (
                child.type === "JSXExpressionContainer" &&
                child.expression.type === "JSXEmptyExpression"
              ) {
                return false;
              }
              return true;
            });

            if (directChildren.length !== 3) {
              context.report({
                node: opening,
                message:
                  ".top-header must have exactly 3 direct children (.brand-area, .main-nav, .header-actions) to keep Tabs centered. Place tab-specific tools inside .brand-area.",
              });
              return;
            }

            const expectedClasses = ["brand-area", "main-nav", "header-actions"];
            for (let i = 0; i < 3; i++) {
              const child = directChildren[i];
              if (child.type !== "JSXElement") {
                context.report({
                  node: child,
                  message: `Direct child #${i + 1} of .top-header must be a concrete element with class "${expectedClasses[i]}", not a conditional expression.`,
                });
                continue;
              }
              const childClass = getJSXAttr(child.openingElement, "className");
              if (!childClass || !exprContainsText(childClass.value, expectedClasses[i])) {
                context.report({
                  node: child.openingElement,
                  message: `Direct child #${i + 1} of .top-header must include "${expectedClasses[i]}".`,
                });
              }
            }
          },
        };
      },
    },
  },
};

export default [
  {
    files: ["src/**/*.{ts,tsx}", "web-ui/src/**/*.{ts,tsx}"],
    linterOptions: {
      reportUnusedDisableDirectives: "off",
    },
    languageOptions: {
      parser: tseslint.parser,
      parserOptions: {
        ecmaVersion: "latest",
        sourceType: "module",
        ecmaFeatures: { jsx: true },
      },
    },
    plugins: {
      focus: focusPlugin,
      "react-hooks": {
        rules: {
          "exhaustive-deps": {
            meta: { schema: [] },
            create: () => ({}),
          },
        },
      },
    },
    rules: {
      "no-dupe-else-if": "error",
      "no-unreachable": "error",
      "focus/no-native-dialogs": "error",
      "focus/no-raw-html-controls": "error",
      "focus/no-anchor-download": "error",
      "focus/no-hardcoded-secrets-or-studio-ips": "error",
    },
  },
  {
    files: [
      "src/components/arc/**/*.{ts,tsx}",
      "web-ui/src/components/arc/**/*.{ts,tsx}",
    ],
    rules: {
      "focus/no-raw-html-controls": "off",
    },
  },
  {
    files: ["src/App.tsx", "web-ui/src/App.tsx"],
    rules: {
      "focus/top-header-three-columns": "error",
    },
  },
];
