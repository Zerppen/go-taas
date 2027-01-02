// User-console error copy mapping. The gateway carries the business code in
// the typed ApiError, while `message` is the backend's English text; the
// end-user playground must not surface that raw diagnostic (for example
// "inference service state invalid"). The console-surface design §8.5 and
// AC20 require the permission-denied state to render a concrete sentence
// and the no-ready-service states to be actionable.

import { errorCode } from './api';

type Translate = (key: string) => string;

// playgroundErrorMessage maps a failed playground/quickstart test call to
// the user-facing copy the design specifies. Unknown failures keep the
// backend message (covers validation errors such as an empty prompt) and
// finally the caller's fallback.
export function playgroundErrorMessage(error: unknown, t: Translate, fallbackKey: string): string {
  switch (errorCode(error)) {
    case 10105:
      return t('uplayground.errorModelUnauthorized');
    case 10301:
    case 10303:
      return t('uplayground.errorNoReadyService');
    case 10037:
      return t('uplayground.errorRateLimited');
    default:
      return error instanceof Error && error.message ? error.message : t(fallbackKey);
  }
}
