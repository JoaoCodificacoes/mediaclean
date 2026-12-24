package clean

import "fmt"

// runFormat sends data to the cleaner for its format. Every Format value is
// listed, so adding a format fails to compile until it is handled here.
func runFormat(j *job, data []byte) ([]byte, error) {
	switch j.format {
	case FormatJPEG:
		return cleanJPEG(j, data)
	case FormatJP2:
		return cleanJP2(j, data)
	case FormatJ2K:
		return cleanJ2KCodestream(j, data)
	case FormatJXL:
		return cleanJXL(j, data)
	case FormatPNG:
		return cleanPNG(j, data)
	case FormatGIF:
		return cleanGIF(j, data)
	case FormatWebP:
		return cleanWebP(j, data)
	case FormatBMP:
		return cleanBMP(j, data)
	case FormatPNM:
		return cleanPNM(j, data)
	case FormatSVG:
		return cleanSVG(j, data)
	case FormatSVGZ, FormatGZIP, FormatTARGZ:
		return cleanGzip(j, data)
	case FormatMP4, FormatMOV, FormatM4A, FormatM4V, FormatM4B, Format3GP, FormatF4V:
		return cleanISOBMFF(j, data)
	case FormatMP3:
		return cleanMP3(j, data)
	case FormatAAC:
		return cleanADTS(j, data)
	case FormatWAV:
		return cleanWAV(j, data)
	case FormatAVI:
		return cleanAVI(j, data)
	case FormatASF:
		return cleanASF(j, data)
	case FormatAIFF:
		return cleanAIFF(j, data)
	case FormatFLAC:
		return cleanFLAC(j, data)
	case FormatZIP:
		return cleanZIP(j, data)
	case FormatODF:
		return cleanODF(j, data)
	case FormatEPUB:
		return cleanEPUB(j, data)
	case FormatTorrent:
		return cleanTorrent(j, data)
	case FormatTAR:
		return cleanTAR(j, data)
	case FormatXML:
		return cleanXML(j, data)
	case FormatCSS:
		return cleanCSS(j, data)
	case FormatPDF:
		return cleanPDF(j, data)
	case FormatMKV, FormatMKA, FormatWebM:
		return cleanMatroska(j, data)
	case FormatOGG:
		return cleanOgg(j, data)
	case FormatTIFF:
		return cleanTIFF(j, data)
	case FormatPSD:
		return cleanPSD(j, data)
	case FormatHEIC, FormatAVIF:
		return cleanHEIF(j, data)
	case FormatCR3:
		return cleanCR3(j, data)
	}
	return nil, fmt.Errorf("%w: no cleaner for %q", ErrUnsupported, j.format)
}
