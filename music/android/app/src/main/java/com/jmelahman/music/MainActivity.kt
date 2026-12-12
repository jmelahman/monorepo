package com.jmelahman.music

import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.SystemBarStyle
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import coil.Coil
import coil.ImageLoader

// The activity only hosts the UI; the state lives in the Model, so it
// survives rotation, and the player in the PlaybackService, so it
// survives the activity.
class MainActivity : ComponentActivity() {
    private val model: Model by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        enableEdgeToEdge(
            statusBarStyle = SystemBarStyle.dark(android.graphics.Color.TRANSPARENT),
            navigationBarStyle = SystemBarStyle.dark(android.graphics.Color.TRANSPARENT),
        )
        super.onCreate(savedInstanceState)
        // Album covers fall back to the phone's saved copies offline.
        Coil.setImageLoader(
            ImageLoader.Builder(applicationContext)
                .components { add(OfflineCovers(applicationContext)) }
                .build(),
        )
        setContent { MusicApp(model) }
    }

    // The web players are watched only while the app is in front.
    override fun onStart() {
        super.onStart()
        model.watchRemote(true)
    }

    override fun onStop() {
        model.watchRemote(false)
        super.onStop()
    }
}
