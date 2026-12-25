'use strict';

class ZenithError extends Error {
  constructor(message) {
    super(message);
    this.name = this.constructor.name;
  }
}
ZenithError.prototype.code = 'internal';
const make = (name, code) => {
  const C = { [name]: class extends ZenithError {} }[name];
  C.prototype.code = code;
  return C;
};

const InvalidArgumentError = make('InvalidArgumentError', 'invalid_argument');
const NotFoundError = make('NotFoundError', 'not_found');
const ClosedError = make('ClosedError', 'closed');
const LockedError = make('LockedError', 'locked');
const SemanticUnavailableError = make('SemanticUnavailableError', 'semantic_unavailable');
const EmbedderMismatchError = make('EmbedderMismatchError', 'embedder_mismatch');
const IncompatibleVersionError = make('IncompatibleVersionError', 'incompatible_version');
const IndexFullError = make('IndexFullError', 'index_full');
const EmbeddingError = make('EmbeddingError', 'embedding');
const LibraryError = make('LibraryError', 'library');
const CancelledError = make('CancelledError', 'cancelled');

const CorruptIndexError = make('CorruptIndexError', 'corrupt');
const UnreadableFileError = make('UnreadableFileError', 'unreadable_file');
const ReadOnlyError = make('ReadOnlyError', 'read_only');

const BY_CODE = {
  corrupt: CorruptIndexError,
  unreadable_file: UnreadableFileError,
  read_only: ReadOnlyError,
  invalid_argument: InvalidArgumentError,
  not_found: NotFoundError,
  closed: ClosedError,
  locked: LockedError,
  semantic_unavailable: SemanticUnavailableError,
  embedder_mismatch: EmbedderMismatchError,
  incompatible_version: IncompatibleVersionError,
  index_full: IndexFullError,
  embedding: EmbeddingError,
  cancelled: CancelledError,
};

module.exports = {
  ZenithError, InvalidArgumentError, NotFoundError, ClosedError, LockedError,
  SemanticUnavailableError, EmbedderMismatchError, IncompatibleVersionError, IndexFullError,
  EmbeddingError, LibraryError, CancelledError, CorruptIndexError, UnreadableFileError, ReadOnlyError, BY_CODE,
};
