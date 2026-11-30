package app.bowtie.tv.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.tv.material3.Button
import androidx.tv.material3.Text
import app.bowtie.core.ViewerErrors
import app.bowtie.core.vm.AppViewModel
import app.bowtie.tv.BowtieColors
import app.bowtie.tv.BowtieDimens
import app.bowtie.tv.BowtieType

/**
 * The saved sign-in couldn't be checked because the server didn't answer
 * (rebooting, asleep, Wi-Fi down). The sign-in is kept, so a TV with no
 * keyboard doesn't have to sign in again: Try again re-checks it.
 */
@Composable
fun UnreachableScreen(
    appViewModel: AppViewModel,
    modifier: Modifier = Modifier,
) {
    val retryFocus = remember { FocusRequester() }
    LaunchedEffect(Unit) { runCatching { retryFocus.requestFocus() } }

    Column(
        modifier = modifier
            .fillMaxSize()
            .background(BowtieColors.bg)
            .padding(BowtieDimens.screenPadding),
        verticalArrangement = Arrangement.Center,
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Column(
            modifier = Modifier.widthIn(max = 520.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
        ) {
            Text(
                text = ViewerErrors.CANT_REACH_SERVER,
                style = BowtieType.body,
                color = BowtieColors.text,
                textAlign = TextAlign.Center,
            )
            Spacer(Modifier.height(24.dp))
            Button(
                onClick = { appViewModel.retry() },
                modifier = Modifier
                    .fillMaxWidth()
                    .focusRequester(retryFocus),
                colors = tvButtonColors(selected = true),
            ) {
                Text(text = "Try again", style = BowtieType.body)
            }
            Spacer(Modifier.height(16.dp))
            Button(
                onClick = { appViewModel.changeServer() },
                colors = tvButtonColors(),
            ) {
                Text(text = "Change server", style = BowtieType.body)
            }
        }
    }
}
