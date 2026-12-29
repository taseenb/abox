import { describe, expect, it } from "vitest";

import { maskQuestion } from "./mask";

/** The browser's copy of the Go masker (cli/internal/mask/question.go): its table's cases, read alike by JavaScript. */

// Fake keys, split so that no committed line looks like one (the secrets guard).
const anthropicKey = "sk-" + "ant-api03-" + "Ab3_x-".repeat(16);
const hostToken = "ghp" + "_" + "aB3d".repeat(9);
const finePAT = "github" + "_pat_" + "11AB_cd".repeat(12);
const chatToken = "xox" + "b-1234567890-" + "Ab3".repeat(8);
const cloudKeyID = "AKIA" + "IOSFODNN7EXAMPLE";
const cloudAPIKey = "AIza" + "Sy0_-".repeat(7);
const pemBlock = "-----BEGIN " + "RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\nq83nR\n-----END " + "RSA PRIVATE KEY-----";
const pgpBlock = "-----BEGIN " + "PGP PRIVATE KEY BLOCK-----\n\nlQOYBGZ\n=Ab3c\n-----END " + "PGP PRIVATE KEY BLOCK-----";
const projectKey = "sk-" + "proj-" + "Zy9".repeat(16);
const groqKey = "gsk" + "_" + "Ab3d".repeat(13);
const xaiKey = "xai" + "-" + "Ab3d".repeat(20);
const hubToken = "hf" + "_" + "AbcDe".repeat(7);
const pplxKey = "pplx" + "-" + "Ab3d".repeat(12);
const liveKey = "sk" + "_live_" + "Ab3d".repeat(6);
const restrictKey = "rk" + "_live_" + "Ab3d".repeat(6);
const cloudSecret = "Ab3/".repeat(10);
const commitID = "3f2c8a1e9b".repeat(4);

describe("maskQuestion", () => {
  it("masks each key shape, as the Go masker does", () => {
    const cases: Array<[string, string, number]> = [
      [`my key is ${anthropicKey}, why does it fail?`, "my key is [masked], why does it fail?", 1],
      [`token ${hostToken}.`, "token [masked].", 1],
      [finePAT, "[masked]", 1],
      [`(${chatToken})`, "([masked])", 1],
      [`id ${cloudKeyID} here`, "id [masked] here", 1],
      [`key=${cloudAPIKey}`, "key=[masked]", 1],
      [`this one:\n${pemBlock}\nis it right?`, "this one:\n[masked]\nis it right?", 1],
      [`this one:\n${pemBlock.slice(0, 40)}\nMIIE`, "this one:\n[masked]", 1],
      [`${anthropicKey} and ${hostToken}`, "[masked] and [masked]", 2],
      [`mine:\n${pgpBlock}\nok?`, "mine:\n[masked]\nok?", 1],
      [`groq ${groqKey}, xai ${xaiKey}, hub ${hubToken}, pplx ${pplxKey}`, "groq [masked], xai [masked], hub [masked], pplx [masked]", 4],
      [`${liveKey} ${restrictKey}`, "[masked] [masked]", 2],
      [`MY_${projectKey} GROQ_${groqKey}`, "MY_[masked] GROQ_[masked]", 2],
      [`aws_secret_access_key = ${cloudSecret}\nregion = us-east-1`, "aws_secret_access_key = [masked]\nregion = us-east-1", 1],
      [`export AWS_SECRET_ACCESS_KEY="${cloudSecret}"`, 'export AWS_SECRET_ACCESS_KEY="[masked]"', 1],
      [`{"AccessKeyId": "${cloudKeyID}", "SecretAccessKey": "${cloudSecret}"}`, '{"AccessKeyId": "[masked]", "SecretAccessKey": "[masked]"}', 2],
      [`${cloudKeyID},${cloudSecret}`, "[masked],[masked]", 2],
      [
        ["p", "o", "u", "s", "r"].map((kind) => "gh" + kind + "_" + "aB3d".repeat(9)).join(" "),
        "[masked] [masked] [masked] [masked] [masked]",
        5,
      ],
    ];
    for (const [question, text, masked] of cases) expect(maskQuestion(question), question.slice(0, 30)).toEqual({ text, masked });
  });

  it("leaves prose and the near misses as they are", () => {
    for (const question of [
      "sk-learn or scikit-learn?",
      `the ask-${"abcdefghij".repeat(3)} flag`,
      `sk-${"a".repeat(19)}`,
      `ghp${"_"}${"a".repeat(29)}`,
      `AKIA${"X".repeat(17)}`,
      "xoxb-short",
      "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----",
      "-----BEGIN PGP PUBLIC KEY BLOCK-----\nmQIN",
      "xai-grok-code-fast-1 or hf_hub_download?",
      `gsk${"_"}${"a".repeat(19)} hf${"_"}${"a".repeat(29)}`,
      `the task-${"abcdefghij".repeat(3)} or ask_live_${"abcdefghij".repeat(3)}`,
      `sha256:${"0a1b2c3d".repeat(8)}`,
      `fixed in ${commitID}, see ${commitID.slice(0, 12)}`,
      `value ${cloudSecret} here`,
      "where does aws_secret_access_key = go?",
      "[masked]",
    ]) {
      expect(maskQuestion(question)).toEqual({ text: question, masked: 0 });
    }
  });
});
