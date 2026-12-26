import ts from "typescript-eslint";
export default [
  ...ts.configs.recommended,
  {
    rules: {
      "no-eval": "error",
      "no-new-func": "error",
      "no-implied-eval": "error",
      "no-restricted-syntax": [
        "error",
        "JSXAttribute[name.name='dangerouslySetInnerHTML']",
      ],
      "@typescript-eslint/no-explicit-any": "error",
    },
  },
];
