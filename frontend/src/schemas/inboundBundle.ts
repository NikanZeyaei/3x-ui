import { z } from 'zod';

const ids = z
  .array(z.number().int().positive())
  .nullable()
  .transform((value) => value ?? []);
export const BundleSchema = z.object({
  id: z.number().int(),
  name: z
    .string()
    .trim()
    .min(1)
    .refine((v) => Array.from(v).length <= 64),
  revision: z.string(),
  paused: z.boolean(),
  clientIds: ids,
  inboundIds: ids,
});
export const BundleListSchema = z.object({
  pending: z.number(),
  bundles: z
    .array(BundleSchema)
    .nullable()
    .transform((rows) => rows ?? []),
  clients: z
    .array(z.object({ id: z.number(), email: z.string(), group: z.string() }))
    .nullable()
    .transform((rows) => rows ?? []),
  inbounds: z
    .array(
      z.object({
        id: z.number(),
        tag: z.string(),
        remark: z.string(),
        protocol: z.string(),
        nodeId: z.number().optional(),
      }),
    )
    .nullable()
    .transform((rows) => rows ?? []),
});
export const BundlePreviewSchema = z.object({
  token: z.string().min(1),
  attach: z.number(),
  detach: z.number(),
  affected: z.number(),
});
export const BundleResultSchema = z.object({
  failed: z.number(),
  deferred: z.boolean().optional(),
  errors: z.array(z.string()),
  nodePending: z.boolean().optional(),
});
export type InboundBundle = z.infer<typeof BundleSchema>;
export type BundlePreview = z.infer<typeof BundlePreviewSchema>;
