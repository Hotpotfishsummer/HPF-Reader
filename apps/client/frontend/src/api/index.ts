export { ApiError, createApiClient } from './client'
export type { ApiClient, ApiClientOptions, ApiPaths, HttpExchange } from './client'
export { createAnnotationsApi, createApi, createAuthApi, createBooksApi, createSourcesApi, createSyncApi } from './endpoints'
export type { Api, LoginInput } from './endpoints'
export { getApi, useApi } from './runtime'
export { createAiApi, getAiAccessToken, isAbortError, QuotaError, registerAiTokenGetter, translateApiError } from './ai'
export type { AiApi, SseEvent, TranslateStreamHandlers, TranslateStreamOptions } from './ai'
export { askBookStream, getBookIndexStatus, IndexRequiredError, recapBookStream } from './ask'
export type {
  AskBookRequest,
  AskHistoryTurn,
  AskSource,
  AskStreamOptions,
  BookIndexStatus,
  RecapBookRequest,
  RecapMeta,
  RecapStreamOptions,
} from './ask'
export type * from './contract'
export { GLOSSARY_SOURCE_PRIORITY, isOverridable } from './contract'