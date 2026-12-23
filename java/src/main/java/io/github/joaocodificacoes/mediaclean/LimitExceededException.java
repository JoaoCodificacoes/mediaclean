package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the file is larger than a limit or exceeds one.
 */
public class LimitExceededException extends FileRefusedException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
    public LimitExceededException(String message) {
        super(message);
    }
}
