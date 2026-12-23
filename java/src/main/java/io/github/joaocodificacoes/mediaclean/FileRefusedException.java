package io.github.joaocodificacoes.mediaclean;

/**
 * Base class of the refusals. The service declines to clean the file; the file is the reason.
 */
public abstract class FileRefusedException extends MediaCleanException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
    public FileRefusedException(String message) {
        super(message);
    }

    /**
     * @param message what failed
     * @param cause the underlying error
     */
    public FileRefusedException(String message, Throwable cause) {
        super(message, cause);
    }
}
