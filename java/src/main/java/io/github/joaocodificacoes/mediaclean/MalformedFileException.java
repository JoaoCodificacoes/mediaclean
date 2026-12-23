package io.github.joaocodificacoes.mediaclean;

/**
 * Thrown when the file claims a format but its structure is broken.
 */
public class MalformedFileException extends FileRefusedException {

    private static final long serialVersionUID = 1L;

    /**
     * @param message what failed
     */
    public MalformedFileException(String message) {
        super(message);
    }
}
