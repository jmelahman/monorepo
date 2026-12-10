package com.jmelahman.music

import android.content.Context
import android.net.Uri
import coil.intercept.Interceptor
import coil.request.ErrorResult
import coil.request.ImageResult
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import org.json.JSONArray
import java.io.File
import java.io.IOException
import java.net.URLDecoder
import java.security.MessageDigest

// Offline is the phone's copy of what the server last said, so the app
// opens, lists what is saved and plays it with no way to reach the
// server: the library, the playlists, the library mixes the sync kept,
// and the covers of the albums kept. Each copy is written whole or not
// at all, and one that can't be read is as good as none.
object Offline {
    // How many of the newest library mixes the phone keeps. The newest
    // one that is wholly saved stays too, however old, until a newer one
    // is, so a mix still downloading never costs the phone the one it can
    // already play.
    const val MIXES = 3

    // Never more than this many, however long no mix finishes saving.
    private const val MIXES_MAX = 14

    private fun dir(context: Context) = File(context.filesDir, "offline")

    private fun write(file: File, text: String) {
        file.parentFile?.mkdirs()
        val tmp = File(file.path + ".tmp")
        tmp.writeText(text)
        if (!tmp.renameTo(file)) tmp.delete()
    }

    private fun <T> cached(file: File, parse: (String) -> T): T? =
        try {
            parse(file.readText())
        } catch (e: IOException) {
            null
        } catch (e: org.json.JSONException) {
            null
        }

    // A file name for anything, however long or oddly spelled.
    private fun key(s: String): String =
        MessageDigest.getInstance("SHA-256").digest(s.toByteArray()).joinToString("") { "%02x".format(it) }

    // ------------------------------------------------------------- reads

    // Each read here asks the server and keeps what it said; its cached
    // twin is that copy, or null.

    private fun libraryFile(context: Context) = File(dir(context), "library.json")

    fun library(context: Context): List<Artist> {
        val text = Api.libraryText()
        val parsed = Api.parseLibrary(text)
        write(libraryFile(context), text)
        return parsed
    }

    fun cachedLibrary(context: Context): List<Artist>? = cached(libraryFile(context), Api::parseLibrary)

    private fun playlistsFile(context: Context) = File(dir(context), "playlists.json")

    fun playlists(context: Context): List<Playlist> {
        val text = Api.playlistsText()
        val parsed = Api.parsePlaylists(text)
        write(playlistsFile(context), text)
        return parsed
    }

    fun cachedPlaylists(context: Context): List<Playlist>? = cached(playlistsFile(context), Api::parsePlaylists)

    private fun playlistFile(context: Context, id: String) = File(dir(context), "playlist/${key(id)}.json")

    fun playlist(context: Context, id: String): Playlist {
        val text = Api.playlistText(id)
        val parsed = Api.parsePlaylist(text)
        write(playlistFile(context, id), text)
        return parsed
    }

    fun cachedPlaylist(context: Context, id: String): Playlist? =
        cached(playlistFile(context, id)) { Api.parsePlaylist(it) }

    fun forgetPlaylist(context: Context, id: String) {
        playlistFile(context, id).delete()
    }

    // ------------------------------------------------------------- mixes

    private fun mixesFile(context: Context) = File(dir(context), "mixes.json")

    // mixes are the library mixes kept, newest first.
    fun mixes(context: Context): List<List<Owned>> = cached(mixesFile(context)) { text ->
        val a = JSONArray(text)
        List(a.length()) { i ->
            val m = a.getJSONArray(i)
            List(m.length()) { Api.parseOwned(m.getJSONObject(it)) }
        }
    }.orEmpty()

    private fun writeMixes(context: Context, mixes: List<List<Owned>>) {
        val a = JSONArray()
        for (m in mixes) a.put(JSONArray().apply { for (o in m) put(Api.ownedJson(o)) })
        write(mixesFile(context), a.toString())
    }

    // keepMix takes the mix the server gives now and settles which mixes
    // the phone keeps, newest first: the newest few, and back to the
    // newest that is wholly saved. onPhone is what is saved, by path.
    fun keepMix(context: Context, mix: List<Owned>, onPhone: Set<String>): List<List<Owned>> {
        val paths = mix.map { it.track.path }
        val all = listOf(mix) + mixes(context).filter { m -> m.map { it.track.path } != paths }
        val whole = all.indexOfFirst { m -> m.isNotEmpty() && m.all { it.track.path in onPhone } }
        val kept = all.take(maxOf(MIXES, whole + 1).coerceAtMost(MIXES_MAX))
        writeMixes(context, kept)
        return kept
    }

    // moveInMixes follows the server's renames of tracks into the mixes
    // kept, as the phone's own copies follow them.
    fun moveInMixes(context: Context, moves: Map<String, String>) {
        if (moves.isEmpty()) return
        val mixes = mixes(context)
        if (mixes.isEmpty()) return
        writeMixes(
            context,
            mixes.map { m ->
                m.map { o -> moves[o.track.path]?.let { o.copy(track = o.track.copy(path = it)) } ?: o }
            },
        )
    }

    fun forgetMixes(context: Context) {
        mixesFile(context).delete()
    }

    // mixOnPhone is the library mix as the phone can play it with no
    // server: the newest mix's saved tracks, topped up from the ones
    // before it, up to size.
    fun mixOnPhone(context: Context, size: Int): List<Owned> {
        val onPhone = Downloads.onPhone(context)
        return mixes(context).flatten()
            .filter { it.track.path in onPhone }
            .distinctBy { it.track.path }
            .take(size)
    }

    // ------------------------------------------------------------ covers

    private fun coversDir(context: Context) = File(dir(context), "covers")

    private fun coverFile(context: Context, artist: String, album: String) =
        File(coversDir(context), key("$artist/$album"))

    // saveCover fetches an album's cover, once; a failure leaves it for
    // the next sync to try.
    fun saveCover(context: Context, artist: String, album: String) {
        val f = coverFile(context, artist, album)
        if (f.length() > 0) return
        val tmp = File(f.path + ".tmp")
        val conn = Api.open(Api.coverUrl(artist, album))
        try {
            if (conn.responseCode !in 200..299) return
            f.parentFile?.mkdirs()
            tmp.outputStream().use { conn.inputStream.copyTo(it) }
            if (!tmp.renameTo(f)) tmp.delete()
        } catch (e: IOException) {
            tmp.delete()
        } finally {
            conn.disconnect()
        }
    }

    // pruneCovers deletes the covers of albums the phone no longer keeps,
    // given as (artist, album).
    fun pruneCovers(context: Context, keep: Set<Pair<String, String>>) {
        val names = keep.mapTo(HashSet()) { (artist, album) -> key("$artist/$album") }
        coversDir(context).listFiles()?.forEach { if (it.name !in names) it.delete() }
    }

    // coverFor is the saved cover a cover URL (Api.coverUrl) names, if
    // the phone has it.
    fun coverFor(context: Context, url: String): File? {
        val uri = Uri.parse(url)
        if (uri.path?.endsWith("/api/cover") != true) return null
        val query = (uri.encodedQuery ?: return null).split('&').associate {
            val (k, v) = (it.split('=', limit = 2) + "").take(2)
            URLDecoder.decode(k, "UTF-8") to URLDecoder.decode(v, "UTF-8")
        }
        val artist = query["artist"] ?: return null
        val album = query["album"] ?: return null
        return coverFile(context, artist, album).takeIf { it.length() > 0 }
    }
}

// OfflineCovers shows an album's saved cover when its cover can't be
// read from the server. The server's is tried first, so a cover edited
// there shows as soon as the phone can reach it.
class OfflineCovers(private val context: Context) : Interceptor {
    override suspend fun intercept(chain: Interceptor.Chain): ImageResult {
        val result = chain.proceed(chain.request)
        if (result !is ErrorResult) return result
        val url = chain.request.data as? String ?: return result
        val file = withContext(Dispatchers.IO) { Offline.coverFor(context, url) } ?: return result
        return chain.proceed(chain.request.newBuilder().data(file).build())
    }
}
